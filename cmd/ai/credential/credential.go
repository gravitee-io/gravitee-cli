// Copyright (C) 2015 The Gravitee team (http://gravitee.io)
//
// Licensed under the Apache License, Version 2.0 (the "License");
// you may not use this file except in compliance with the License.
// You may obtain a copy of the License at
//
//         http://www.apache.org/licenses/LICENSE-2.0
//
// Unless required by applicable law or agreed to in writing, software
// distributed under the License is distributed on an "AS IS" BASIS,
// WITHOUT WARRANTIES OR CONDITIONS OF ANY KIND, either express or implied.
// See the License for the specific language governing permissions and
// limitations under the License.

// Package credential holds `gctl ai credential`: the Gamma core credential
// vault ({GAMMA}/credentials). Secret values enter only on stdin or in a
// -f file and never leave: every response masks secretReferences whole.
package credential

import (
	"encoding/json"
	"net/url"
	"reflect"
	"regexp"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// NewCredentialCmd builds `gctl ai credential`.
func NewCredentialCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("credential", "Manage Gamma credentials", "credentials")
	aicmd.ROHelp(cmd, "Browse Gamma credentials", "")

	list := aileaf.ListLeaf(f, aileaf.Help{
		Use: "list", Short: "List Gamma credentials",
		Long: "List the credentials of the Gamma vault (GET {GAMMA}/credentials). secretReferences is masked: a " +
			"reference names where a secret is stored, which no caller needs.",
		Example: "  gctl ai credential list\n  gctl ai credential list --all -o json",
	}, aicmd.NoArgs, true, []aicmd.Column{
		aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("STRATEGY", "strategy"),
		aileaf.Col("MANAGED", "managed"), aileaf.Col("UPDATED", "updatedAt"),
	}, func(svc gamma.Service, _ []string, opts gamma.ListOpts) (gamma.Page, error) {
		return svc.CredentialList(opts)
	})

	get := aileaf.ReadLeaf(f, aileaf.Help{
		Use: "get <id>", Short: "Show a Gamma credential",
		Long:    "Show one credential (GET {GAMMA}/credentials/{id}). Secret values are never returned and secretReferences is masked.",
		Example: "  gctl ai credential get <id> -o json",
	}, aicmd.ExactArgs("id"), func(svc gamma.Service, a []string) ([]byte, error) {
		if err := aileaf.ValidateID("credential id", a[0]); err != nil {
			return nil, err
		}

		return svc.CredentialGet(a[0])
	})

	consumers := aileaf.ListLeaf(f, aileaf.Help{
		Use: "consumers <id>", Short: "List the APIs that use a Gamma credential",
		Long:    "List what uses a credential (GET {GAMMA}/credentials/{id}/consumers). Check it before a rotate or delete.",
		Example: "  gctl ai credential consumers <id> -o json",
	}, aicmd.ExactArgs("id"), false, []aicmd.Column{aileaf.Col("ID", "id"), aileaf.Col("NAME", "name"), aileaf.Col("TYPE", "type")},
		func(svc gamma.Service, a []string, _ gamma.ListOpts) (gamma.Page, error) {
			if err := aileaf.ValidateID("credential id", a[0]); err != nil {
				return gamma.Page{}, err
			}

			data, err := svc.CredentialConsumers(a[0])
			if err != nil {
				return gamma.Page{}, err
			}

			return consumersPage(data)
		})

	cmd.AddCommand(list, get, consumers, newCreateCmd(f), newUpdateCmd(f), newRotateCmd(f), newDeleteCmd(f))

	return cmd
}

func consumersPage(data []byte) (gamma.Page, error) {
	var env struct {
		Data []json.RawMessage `json:"data"`
	}

	if err := json.Unmarshal(data, &env); err != nil {
		return gamma.Page{}, clierr.New(clierr.CodeError, "the server response is not JSON").WithCause(err)
	}

	if env.Data == nil {
		env.Data = []json.RawMessage{}
	}

	return gamma.Page{Items: env.Data, Page: 1, PerPage: len(env.Data), TotalCount: len(env.Data)}, nil
}

func target(f *factory.Factory) *aicmd.Target {
	t := aicmd.TargetOf(f)

	return &t
}

// secretFields are the value keys the server requires, exactly, for each
// strategy ("A BEARER credential needs exactly the secret fields [token]").
var secretFields = map[string][]string{
	"API_KEY":         {"value"},
	"BEARER":          {"token"},
	"SERVICE_ACCOUNT": {"serviceAccountKey"},
	"BASIC":           {"password", "username"},
	"OAUTH2":          {"clientId", "clientSecret"},
}

// stdinField is the value key --secret-stdin fills for strategy. A
// strategy with two secret fields cannot take one stdin value.
func stdinField(strategy string) (string, error) {
	fields, known := secretFields[strategy]

	switch {
	case !known:
		return "value", nil
	case len(fields) == 1:
		return fields[0], nil
	default:
		return "", clierr.Usage("a %s credential needs the secret fields %s: --secret-stdin carries one value",
			strategy, strings.Join(fields, ", ")).
			WithHint(`put them in -f: {"values": {` + quotedKeys(fields) + `}}`)
	}
}

// checkValueKeys refuses values whose keys are not exactly the strategy's
// secret fields (exit 2, before any call): the server refuses them with
// 400. An unknown strategy is left to the server.
func checkValueKeys(strategy string, values map[string]any) error {
	fields, known := secretFields[strategy]
	if !known {
		return nil
	}

	got := make([]string, 0, len(values))
	for k := range values {
		got = append(got, k)
	}

	sort.Strings(got)

	if strings.Join(got, ",") == strings.Join(fields, ",") {
		return nil
	}

	return clierr.Usage("a %s credential needs exactly the secret fields [%s], got [%s]: nothing was sent",
		strategy, strings.Join(fields, ", "), clierr.Sanitize(strings.Join(got, ", "))).
		WithHint(`values: {` + quotedKeys(fields) + `}`)
}

func quotedKeys(fields []string) string {
	q := make([]string, len(fields))
	for i, k := range fields {
		q[i] = `"` + k + `": "…"`
	}

	return strings.Join(q, ", ")
}

// registerValues registers every string below values, at any depth, with the
// scrubber and returns a copy with each value masked whole, for the
// plan digest: the digest keeps the set of value keys, never a value.
func registerValues(values map[string]any) map[string]any {
	masked := make(map[string]any, len(values))

	for k, v := range values {
		aileaf.RegisterSecrets(v, true)
		masked[k] = redact.Mask
	}

	return masked
}

func withMaskedValues(body map[string]any, masked map[string]any) map[string]any {
	out := make(map[string]any, len(body))
	for k, v := range body {
		out[k] = v
	}

	out["values"] = masked

	return out
}

type createOpts struct {
	confirm                      aicmd.ConfirmOpts
	file, name, strategy, header string
	secretStdin                  bool
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &createOpts{}

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create a Gamma credential",
		Long: "Create a credential in the Gamma vault (POST {GAMMA}/credentials {name, strategy, configuration, " +
			"values}). The secret is read from stdin with --secret-stdin, or the whole body from -f, never from a " +
			"flag. --secret-stdin stores it under the strategy's one secret field: API_KEY value, BEARER token, " +
			"SERVICE_ACCOUNT serviceAccountKey. BASIC (username, password) and OAUTH2 (clientId, clientSecret) need " +
			"two values: put them in -f. Values whose keys are not the strategy's secret fields exit 2. A name that already exists exits 6 and sends nothing. The command reads the " +
			"credential back and exits 6 if it differs.",
		Example: "  gctl ai credential create --name my-key --strategy API_KEY --header-name X-Api-Key --secret-stdin < key.txt\n" +
			"  gctl ai credential create -f credential.json --dry-run -o json",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return runCreate(f, c, opts)
		},
	}

	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "The whole body {name, strategy, configuration, values} as JSON")
	cmd.Flags().StringVar(&opts.name, "name", "", "Credential name")
	cmd.Flags().StringVar(&opts.strategy, "strategy", "", "Strategy: "+strings.Join(gamma.CredentialStrategies, ", "))
	cmd.Flags().StringVar(&opts.header, "header-name", "", "configuration.headerName (API_KEY)")
	cmd.Flags().BoolVar(&opts.secretStdin, "secret-stdin", false, "Read the secret value from stdin")
	cmdmeta.FlagEnum(cmd, "strategy", gamma.CredentialStrategies...)
	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

//nolint:gocognit,gocyclo,cyclop,funlen // one linear validate → plan → write → read-back sequence
func runCreate(f *factory.Factory, c *cobra.Command, opts *createOpts) error {
	var body map[string]any

	if opts.file != "" {
		if opts.name != "" || opts.strategy != "" || opts.header != "" || opts.secretStdin {
			return clierr.Usage("-f cannot be combined with --name, --strategy, --header-name or --secret-stdin")
		}

		doc, err := aileaf.ReadJSONObject(f, opts.file)
		if err != nil {
			return err
		}

		body = doc
	} else {
		if !opts.secretStdin {
			return clierr.Usage("pass the secret with --secret-stdin (or the whole body with -f)")
		}

		body = map[string]any{"name": opts.name, "strategy": opts.strategy, "configuration": map[string]any{}}
		if opts.header != "" {
			body["configuration"] = map[string]any{"headerName": opts.header}
		}
	}

	name, _ := body["name"].(string)
	strategy, _ := body["strategy"].(string)

	if strings.TrimSpace(name) == "" {
		return clierr.Usage("a name is required (--name)")
	}

	if err := aileaf.StringFlagEnum("strategy", strategy, gamma.CredentialStrategies); err != nil {
		return err
	}

	if opts.secretStdin {
		field, err := stdinField(strategy)
		if err != nil {
			return err
		}

		secret, err := aileaf.ReadSecretStdin(f, "--secret-stdin")
		if err != nil {
			return err
		}

		body["values"] = map[string]any{field: secret}
	}

	values, _ := body["values"].(map[string]any)
	if len(values) == 0 {
		return clierr.Usage("the credential has no values: pass --secret-stdin or values in -f")
	}

	planBody := withMaskedValues(body, registerValues(values))
	aileaf.RegisterSecrets(body, false)

	if err := checkValueKeys(strategy, values); err != nil {
		return err
	}

	svc, err := aileaf.Service(f)
	if err != nil {
		return err
	}

	if id, ferr := findByName(svc, name); ferr != nil {
		return ferr
	} else if id != "" {
		return clierr.Conflict("a credential with this name already exists; nothing was created").
			WithHint("run 'gctl ai credential update' to change it")
	}

	plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)
	plan.Add(aicmd.PlanItem{Action: "create", Method: "POST", Path: "{GAMMA}/credentials", Kind: "Credential",
		Description: "strategy " + strategy, BodyDigest: aicmd.BodyDigest(planBody)})
	plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{GAMMA}/credentials/{id}"})
	plan.Note("the request carries a secret value (read from stdin or the file, never printed)")

	proceed, err := aicmd.Confirm(f, opts.confirm, plan)
	if !proceed || err != nil {
		return err
	}

	created, err := svc.CredentialCreate(body)
	if err != nil {
		return err
	}

	id := aileaf.Field(decodeOrNil(created), "id")
	if id == "" {
		if id, err = findByName(svc, name); err != nil {
			return err
		}
	}

	if id == "" {
		return aileaf.ReadBackMismatch("the new credential is not listed")
	}

	after, err := svc.CredentialGet(id)
	if err != nil {
		return err
	}

	got := decodeOrNil(after)
	if aileaf.Field(got, "name") != name || aileaf.Field(got, "strategy") != strategy {
		return aileaf.ReadBackMismatch("the credential name or strategy differs")
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "created", Target: target(f),
		Fields: map[string]any{"name": name, "strategy": strategy}})
}

func decodeOrNil(data []byte) any {
	v, err := aileaf.Decode(data)
	if err != nil {
		return nil
	}

	return v
}

// findByName returns the id of the credential with this exact name, or "".
func findByName(svc gamma.Service, name string) (string, error) {
	page, err := svc.CredentialList(gamma.ListOpts{All: true})
	if err != nil {
		return "", err
	}

	for _, raw := range page.Items {
		var item struct {
			ID   string `json:"id"`
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &item) == nil && item.Name == name {
			return item.ID, nil
		}
	}

	return "", nil
}

// updatableKeys are the keys update sends (strategy is refused by the
// server; values go through rotate).
var updatableKeys = []string{"name", "configuration"}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts aicmd.ConfirmOpts
		file string
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update a Gamma credential",
		Long: "Change a credential's name or configuration (PUT {GAMMA}/credentials/{id} {name, configuration}). " +
			"The command reads the credential, merges the file's name and configuration into it and sends the PUT " +
			"only when something changes (a second identical run sends none). The server keeps the stored secret; " +
			"change it with 'gctl ai credential rotate'. strategy and values in the file exit 2. A field that reads " +
			"back masked (for example a URL with userinfo) must be set in the file: a body holding the mask " +
			"exits 2 and sends nothing. A change of a configuration URL, URI, endpoint, host, issuer or audience " +
			"(the place the stored secret may be sent) makes the update dangerous: confirm it with --confirm.",
		Example: "  gctl ai credential update <id> -f change.json --dry-run -o json\n  gctl ai credential update <id> -f change.json",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, a []string) error {
			id := a[0]
			if err := aileaf.ValidateID("credential id", id); err != nil {
				return err
			}

			change, err := aileaf.ReadJSONObject(f, file)
			if err != nil {
				return err
			}

			for k := range change {
				if k == "strategy" || k == "values" || k == "secretReferences" {
					return clierr.Usage("update cannot change %s", k).
						WithHint("strategy is fixed; change the secret with 'gctl ai credential rotate'")
				}
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.CredentialGet(id)
			if err != nil {
				return err
			}

			cur, _ := decodeOrNil(before).(map[string]any)
			body := map[string]any{}

			for _, k := range updatableKeys {
				if v, ok := change[k]; ok {
					body[k] = v
				} else if v, ok := cur[k]; ok {
					body[k] = v
				}
			}

			// The GET is redacted: a field the file does not set can read
			// back masked, and the file itself may hold a masked value.
			// Either would overwrite the stored value with the mask.
			if p := aileaf.MaskedPath(body); p != "" {
				return aileaf.MaskedValueError(p, "set this field to its real value in the file (name and "+
					"configuration are sent whole), or drop the masked value")
			}

			aileaf.RegisterSecrets(body, false)

			plan := aileaf.NewPlan(f, c, cmdmeta.TierWrite)

			if sameKeys(cur, body) {
				plan.Note("no change: the credential already has these values, no PUT is sent")

				if opts.DryRun {
					_, cerr := aicmd.Confirm(f, opts, plan)

					return cerr
				}

				return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "unchanged", Target: target(f)})
			}

			// T4 credential egress: a configuration that may name where
			// the stored secret is sent (token URL, endpoint) moving
			// makes the update dangerous.
			for _, key := range movedEndpoints(cur["configuration"], body["configuration"]) {
				plan.Tier = cmdmeta.TierDangerous
				plan.Note("configuration." + key + " changes: the stored secret may be sent to another endpoint")
			}

			plan.Add(aicmd.PlanItem{Action: "update", Method: "PUT", Path: "{GAMMA}/credentials/" + id, Kind: "Credential",
				ID: id, BeforeDigest: aicmd.BeforeDigest(before), BodyDigest: aicmd.BodyDigest(body)})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{GAMMA}/credentials/" + id})

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if _, werr := svc.CredentialUpdate(id, body); werr != nil {
				return werr
			}

			after, err := svc.CredentialGet(id)
			if err != nil {
				return err
			}

			got, _ := decodeOrNil(after).(map[string]any)
			if !sameKeys(got, body) {
				return aileaf.ReadBackMismatch("the credential name or configuration differs")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "updated", Target: target(f),
				Fields: map[string]any{"name": aileaf.Field(got, "name")}})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The change {name?, configuration?} as JSON; - for stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkWrite(cmd, cmdmeta.DryRunClient)
	cmdmeta.MaxTier(cmd, cmdmeta.TierDangerous) // a moved endpoint
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// endpointKeyRE names a configuration key that holds where a credential is
// used: a URL, URI, endpoint, host, issuer or audience.
var endpointKeyRE = regexp.MustCompile(`(?i)(url|uri|endpoint|host|issuer|audience)s?$`)

// movedEndpoints lists the configuration keys (at any depth, dotted) whose
// value names an endpoint and differs between before and after: a key
// matching endpointKeyRE, or any string value that is an http(s) URL. A key
// that is added or removed counts as moved.
func movedEndpoints(before, after any) []string {
	b, a := map[string]any{}, map[string]any{}
	flatten(norm(before), "", b)
	flatten(norm(after), "", a)

	seen := map[string]bool{}

	var out []string

	check := func(k string) {
		if seen[k] {
			return
		}

		seen[k] = true

		last := k[strings.LastIndex(k, ".")+1:]
		if !endpointKeyRE.MatchString(last) && !isURL(b[k]) && !isURL(a[k]) {
			return
		}

		if !reflect.DeepEqual(destination(b[k]), destination(a[k])) {
			out = append(out, k)
		}
	}

	for k := range a {
		check(k)
	}

	for k := range b {
		check(k)
	}

	sort.Strings(out)

	return out
}

func flatten(v any, prefix string, out map[string]any) {
	m, ok := v.(map[string]any)
	if !ok {
		if prefix != "" {
			out[prefix] = v
		}

		return
	}

	for k, c := range m {
		p := k
		if prefix != "" {
			p = prefix + "." + k
		}

		flatten(c, p, out)
	}
}

// destination is where a URL value sends traffic: scheme, host and path,
// without userinfo (which reads back masked) or query. Other values are
// compared as they are.
func destination(v any) any {
	s, ok := v.(string)
	if !ok || !isURL(s) {
		return v
	}

	u, err := url.Parse(s)
	if err != nil {
		return v
	}

	return strings.ToLower(u.Scheme) + "://" + strings.ToLower(u.Host) + u.EscapedPath()
}

func isURL(v any) bool {
	s, ok := v.(string)

	return ok && (strings.HasPrefix(strings.ToLower(s), "https://") || strings.HasPrefix(strings.ToLower(s), "http://"))
}

// sameKeys reports whether cur holds every key of want with an equal value.
func sameKeys(cur, want map[string]any) bool {
	for k, v := range want {
		if !reflect.DeepEqual(norm(cur[k]), norm(v)) {
			return false
		}
	}

	return true
}

func norm(v any) any {
	data, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(data, &out)

	return out
}

//nolint:gocognit,cyclop,funlen // one linear validate → plan → confirm → write → read-back sequence, kept in one place so the order is reviewable
func newRotateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts        aicmd.ConfirmOpts
		file        string
		secretStdin bool
	)

	cmd := &cobra.Command{
		Use:   "rotate <id>",
		Short: "Rotate the secret of a Gamma credential",
		Long: "Replace the stored secret of a credential (POST {GAMMA}/credentials/{id}/_rotate {values}). The new " +
			"secret is read from stdin with --secret-stdin (stored under the secret field of the credential's " +
			"strategy, as for create), or the values object from -f (BASIC and OAUTH2 need -f). Replacing " +
			"a credential is dangerous: every consumer switches to the new secret at once, so confirm with --confirm " +
			"<token> from --dry-run. The token binds the credential, its redacted before-state, the names of the " +
			"values and the consumer count, never a secret value: a token from a --dry-run with one secret also " +
			"confirms a rotate to another. The command reads the credential back and exits 6 if it was not updated.",
		Example: "  gctl ai credential rotate <id> --secret-stdin --dry-run -o json < new.txt\n" +
			"  gctl ai credential rotate <id> --secret-stdin --confirm <token> < new.txt",
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, a []string) error {
			id := a[0]
			if err := aileaf.ValidateID("credential id", id); err != nil {
				return err
			}

			var (
				values map[string]any
				secret string
			)

			switch {
			case secretStdin && file != "":
				return clierr.Usage("pass either --secret-stdin or -f, not both")
			case secretStdin:
				s, err := aileaf.ReadSecretStdin(f, "--secret-stdin")
				if err != nil {
					return err
				}

				secret = s
			case file != "":
				doc, err := aileaf.ReadJSONObject(f, file)
				if err != nil {
					return err
				}

				values = doc
				if v, ok := doc["values"].(map[string]any); ok {
					values = v
				}
			default:
				return clierr.Usage("pass the new secret with --secret-stdin (or a values object with -f)")
			}

			if !secretStdin && len(values) == 0 {
				return clierr.Usage("no values to rotate")
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.CredentialGet(id)
			if err != nil {
				return err
			}

			// The values keys follow the stored strategy.
			strategy := aileaf.Field(decodeOrNil(before), "strategy")

			if secretStdin {
				field, ferr := stdinField(strategy)
				if ferr != nil {
					return ferr
				}

				values = map[string]any{field: secret}
			}

			masked := registerValues(values)

			if kerr := checkValueKeys(strategy, values); kerr != nil {
				return kerr
			}

			consumers := 0
			if data, cerr := svc.CredentialConsumers(id); cerr == nil {
				if p, perr := consumersPage(data); perr == nil {
					consumers = len(p.Items)
				}
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)
			plan.Add(aicmd.PlanItem{Action: "rotate", Method: "POST", Path: "{GAMMA}/credentials/" + id + "/_rotate",
				Kind: "Credential", ID: id, BeforeDigest: aicmd.BeforeDigest(before),
				BodyDigest: aicmd.BodyDigest(map[string]any{"values": masked})})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{GAMMA}/credentials/" + id})
			plan.Note(consumerNote(consumers))

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if _, werr := svc.CredentialRotate(id, map[string]any{"values": values}); werr != nil {
				return werr
			}

			after, err := svc.CredentialGet(id)
			if err != nil {
				return err
			}

			b, a2 := decodeOrNil(before), decodeOrNil(after)
			if aileaf.Field(a2, "updatedAt") == aileaf.Field(b, "updatedAt") && aileaf.Field(a2, "rotatedAt") == aileaf.Field(b, "rotatedAt") {
				return aileaf.ReadBackMismatch("updatedAt and rotatedAt did not change")
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "rotated", Target: target(f),
				Fields: map[string]any{"rotatedAt": aileaf.Field(a2, "rotatedAt"), "consumers": consumers}})
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "The new values object as JSON")
	cmd.Flags().BoolVar(&secretStdin, "secret-stdin", false, "Read the new secret value from stdin")
	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func consumerNote(n int) string {
	if n == 0 {
		return "no consumer uses this credential"
	}

	return "consumers using this credential switch at once: " + itoa(n)
}

func itoa(n int) string {
	b, _ := json.Marshal(n)

	return string(b)
}

func newDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:   "delete <id>",
		Short: "Delete a Gamma credential",
		Long: "Delete a credential (DELETE {GAMMA}/credentials/{id}). The plan lists how many consumers use it. " +
			"Dangerous: confirm with --confirm <token> from --dry-run. The command reads the credential back and " +
			"exits 6 if it still exists.",
		Example: "  gctl ai credential delete <id> --dry-run -o json\n  gctl ai credential delete <id> --confirm <token>",
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, a []string) error {
			id := a[0]
			if err := aileaf.ValidateID("credential id", id); err != nil {
				return err
			}

			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			before, err := svc.CredentialGet(id)
			if err != nil {
				return err
			}

			data, err := svc.CredentialConsumers(id)
			if err != nil {
				return err
			}

			page, err := consumersPage(data)
			if err != nil {
				return err
			}

			plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)
			plan.Add(aicmd.PlanItem{Action: "delete", Method: "DELETE", Path: "{GAMMA}/credentials/" + id,
				Kind: "Credential", ID: id, BeforeDigest: aicmd.BeforeDigest(before)})
			plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{GAMMA}/credentials/" + id})
			plan.Note(consumerNote(len(page.Items)))

			proceed, err := aicmd.Confirm(f, opts, plan)
			if !proceed || err != nil {
				return err
			}

			if err := svc.CredentialDelete(id); err != nil {
				return err
			}

			if _, err := svc.CredentialGet(id); err == nil {
				return aileaf.ReadBackMismatch("the credential still exists")
			} else if !aileaf.IsNotFound(err) {
				return err
			}

			return aicmd.PrintAction(f, aicmd.Action{ID: id, Status: "deleted", Target: target(f)})
		},
	}

	aicmd.AddConfirmFlags(cmd, &opts)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunClient)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}
