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

package esm

import (
	"encoding/json"
	"net/http"
	"slices"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

const connectionsPath = "{ESM}/connections"

// connectionFields are the writable fields of a connection (spec
// UpdateConnectionRequest; crossId is immutable).
var connectionFields = []string{"name", "description", "groups", "target", "security"}

// connectionReadOnlyFields are the other fields of ConnectionResponse: a
// patch copied from `connection get` may carry them; they are ignored.
var connectionReadOnlyFields = []string{"id", "crossId", "createdAt", "updatedAt"}

// ConnectionEscalations lists why a connection update is dangerous (07 T4:
// a credential replaced; credential egress: the stored credentials sent to
// another target). Any reason makes the plan dangerous.
func ConnectionEscalations(current, desired map[string]any, secretStdin bool) []string {
	var reasons []string

	if secretStdin {
		reasons = append(reasons, "a credential is replaced (--secret-stdin)")
	}

	switch {
	case current["security"] != nil && desired["security"] == nil:
		// A PUT without a security block drops the stored credentials
		// (spikes WP12-C3-1).
		reasons = append(reasons, "the security block is removed: the stored credentials are dropped")
	case !leaf.Same(current["security"], desired["security"]):
		reasons = append(reasons, "the security block changes: how the connection authenticates changes")
	}

	if sec, _ := current["security"].(map[string]any); len(sec) > 0 && !leaf.Same(current["target"], desired["target"]) {
		reasons = append(reasons, "the target changes while the connection stores credentials: they would be sent to the new target")
	}

	return reasons
}

var connectionColumns = []aicmd.Column{
	leaf.Col("id", "id"),
	leaf.Col("name", "name"),
	leaf.Col("target", "target.type"),
	leaf.Col("protocol", "security.protocol"),
	leaf.Col("groups", "groups"),
}

// secretField is the field of a SASL mechanism that holds its secret.
var secretField = map[string]string{
	"PLAIN": "password", "SCRAM-SHA-256": "password", "SCRAM-SHA-512": "password",
	"OAUTHBEARER": "clientSecret", "OAUTHBEARER_TOKEN": "token",
}

func readLeaf(cmd *cobra.Command) *cobra.Command {
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

func newConnectionListCmd(f *factory.Factory) *cobra.Command {
	var (
		search string
		page   aicmd.PageOpts
	)

	cmd := &cobra.Command{
		Use:     "list",
		Short:   "List ESM connections",
		Long:    "List the Kafka explorer connections you may see.",
		Example: `  gctl ai esm connection list -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := page.Validate(); err != nil {
				return err
			}

			p, err := f.AI().ListESMConnections(search, leaf.PageFlags(page))
			if err != nil {
				return err
			}

			return leaf.PrintPage(f, p, connectionColumns)
		},
	}

	cmd.Flags().StringVar(&search, "search", "", "Text in the name or description")
	aicmd.AddPageFlags(cmd, &page)

	return readLeaf(cmd)
}

func newConnectionGetCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "get <id>",
		Short:   "Show an ESM connection",
		Long:    "Show one connection: its target and security overlay. SASL and SSL secrets are never printed.",
		Example: `  gctl ai esm connection get <id> -o json`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().GetESMConnection(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd)
}

func newConnectionSchemaCmd(f *factory.Factory) *cobra.Command {
	var target string

	cmd := &cobra.Command{
		Use:     "schema",
		Short:   "Show the ESM connection schema",
		Long:    "Show the JSON schema of a connection's security overlay for a target kind (CLUSTER or KAFKA_SERVICE).",
		Example: `  gctl ai esm connection schema --target CLUSTER -o json`,
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if target != "" && target != "CLUSTER" && target != "KAFKA_SERVICE" {
				return clierr.Usage("invalid --target %q", clierr.Sanitize(target)).WithHint("allowed values are CLUSTER, KAFKA_SERVICE")
			}

			data, err := f.AI().ESMConnectionSchema(target)
			if err != nil {
				return err
			}

			return aileaf.PrintSchema(f, data)
		},
	}

	cmd.Flags().StringVar(&target, "target", "", "Target kind: CLUSTER (default) or KAFKA_SERVICE")
	cmdmeta.FlagEnum(cmd, "target", "CLUSTER", "KAFKA_SERVICE")

	return readLeaf(cmd)
}

func newConnectionPermissionsCmd(f *factory.Factory) *cobra.Command {
	cmd := &cobra.Command{
		Use:     "permissions <id>",
		Short:   "Show your permissions on an ESM connection",
		Long:    "Show what the token may do on one connection (CONFIGURATION and MEMBER: C, R, U, D).",
		Example: `  gctl ai esm connection permissions <id>`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(_ *cobra.Command, args []string) error {
			data, err := f.AI().ESMConnectionPermissions(args[0])
			if err != nil {
				return err
			}

			return leaf.PrintObject(f, data)
		},
	}

	return readLeaf(cmd)
}

// connectionBody reads -f and, with --secret-stdin, puts the secret read
// from stdin in the SASL mechanism's secret field (07 P1b-5).
func connectionBody(f *factory.Factory, file string, secretStdin bool) (map[string]any, error) {
	body, err := leaf.ReadBody(f, file)
	if err != nil {
		return nil, err
	}

	if !secretStdin {
		return body, nil
	}

	mech, _ := leaf.Dig(body, "security.sasl.mechanism").(map[string]any)
	kind, _ := mech["type"].(string)

	field, ok := secretField[kind]
	if mech == nil || !ok {
		return nil, clierr.Usage("--secret-stdin needs security.sasl.mechanism.type PLAIN, SCRAM-SHA-256, SCRAM-SHA-512, " +
			"OAUTHBEARER or OAUTHBEARER_TOKEN in the file")
	}

	secret, err := leaf.ReadSecretStdin(f)
	if err != nil {
		return nil, err
	}

	mech[field] = secret

	return body, nil
}

func newConnectionCreateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts        aicmd.ConfirmOpts
		file        string
		secretStdin bool
	)

	cmd := &cobra.Command{
		Use:   "create",
		Short: "Create an ESM connection",
		Long: "Create a Kafka explorer connection from a file ({name, description?, groups?, target{type: CLUSTER|" +
			"KAFKA_SERVICE|DIRECT_BROKER, …}, security?}). The server saves it without connecting. Pass the SASL " +
			"secret with --secret-stdin, never in a flag; it is never returned. Names are unique: when a " +
			"connection with the name exists, a re-run of the same file is status \"exists\" with nothing sent; other " +
			"values, or a SASL secret (never readable, so never comparable), are refused (exit 6).",
		Example: `  gctl ai esm connection create -f conn.json --dry-run
  printf '%s\n' "$SASL_PASSWORD" | gctl ai esm connection create -f conn.json --secret-stdin`,
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := connectionBody(f, file, secretStdin)
			if err != nil {
				return err
			}

			name, _ := body["name"].(string)
			if name == "" {
				return clierr.Usage("the connection file needs a name")
			}

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("create", http.MethodPost, connectionsPath, "esm-connection", name, body, nil)},
				Do: func() (aicmd.Action, error) {
					created, cerr := f.AI().CreateESMConnection(body)
					if cerr != nil {
						return aicmd.Action{}, cerr
					}

					return connectionReadBack(f, leaf.IDOf(created), body, "created")
				},
			}

			// The server refuses a second connection with a name (409
			// CONFLICT, spike WP12-C2-1): read first, so a re-run of the
			// same file is "exists" with no POST.
			existing, found, err := existingConnection(f, name)

			switch {
			case err != nil:
				return err
			case !found:
				return leaf.Run(f, m)
			}

			id := leaf.IDOf(existing)

			// A stored secret is never readable, so a connection that uses one
			// (or a create that sets one) cannot be proven equal; other values
			// differ from the file.
			if secretStdin || storesSecret(existing) ||
				leaf.CheckReadBack(leaf.Observed(existing, connectionFields...), leaf.Pick(body, connectionFields...)) != nil {
				return clierr.Conflict("an ESM connection named %q already exists (id %s) with other or unverifiable values",
					clierr.Sanitize(name), clierr.Sanitize(id)).
					WithHint("change it with `gctl ai esm connection update " + clierr.Sanitize(id) + " -f <file>`, or choose another name")
			}

			return leaf.Exists(f, m, aicmd.Action{ID: id, Fields: leaf.Observed(existing, "name", "crossId", "target", "groups")})
		},
	}

	connectionWriteFlags(cmd, &file, &secretStdin)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}

// existingConnection reads the connection named exactly name; found is
// false when no listed connection has it (the list search also matches
// parts of names and descriptions).
func existingConnection(f *factory.Factory, name string) (data []byte, found bool, err error) {
	listed, err := f.AI().ListESMConnections(name, gamma.ListOpts{All: true})
	if err != nil {
		return nil, false, err
	}

	id, ok := leaf.FindByName(listed, name)
	if !ok {
		return nil, false, nil
	}

	data, err = f.AI().GetESMConnection(id)

	return data, err == nil, err
}

// storesSecret reports a connection whose SASL mechanism holds a secret
// (the server never returns it).
func storesSecret(data []byte) bool {
	doc, err := leaf.Decode(data)
	if err != nil {
		return true
	}

	kind, _ := leaf.Dig(doc, "security.sasl.mechanism.type").(string)
	_, secret := secretField[kind]

	return secret
}

func connectionWriteFlags(cmd *cobra.Command, file *string, secretStdin *bool) {
	leaf.FileFlag(cmd, file, "Connection file (JSON or YAML)")
	cmd.Flags().BoolVar(secretStdin, "secret-stdin", false, "Read the SASL secret (password, client secret or token) from stdin")
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)
}

// connectionReadBack reads the connection after a write: every field the
// write sent must read back as sent (connectionDiff), or the run exits 6.
func connectionReadBack(f *factory.Factory, id string, want map[string]any, status string) (aicmd.Action, error) {
	back, err := f.AI().GetESMConnection(id)
	if err != nil {
		return aicmd.Action{}, err
	}

	if diff := connectionDiff(leaf.Observed(back, connectionFields...), want); len(diff) > 0 {
		return aicmd.Action{}, clierr.Conflict("the read-back differs from the intended state: %s", strings.Join(diff, ", ")).
			WithHint("re-read the connection with 'gctl ai esm connection get " + clierr.Sanitize(id) + "'; another writer may have changed it")
	}

	return aicmd.Action{ID: id, Status: status, Fields: leaf.Observed(back, "name", "crossId", "target", "groups")}, nil
}

// connectionDiff lists the writable fields of want that observed does not
// hold as sent. The SASL secret is never returned, so it is not compared;
// a value read back masked cannot be compared; an empty text or list reads
// back absent (live 4.14.3: "groups": [] is not returned); fields the
// server adds are not compared. A removed security block must read back
// absent.
func connectionDiff(observed, want map[string]any) []string {
	want = withoutSecret(want)

	var diff []string

	for _, k := range connectionFields {
		v, sent := want[k]
		if sent && !covers(v, observed[k]) {
			diff = append(diff, k)
		}
	}

	return diff
}

// withoutSecret is a copy of a connection body without the SASL
// mechanism's secret field.
func withoutSecret(body map[string]any) map[string]any {
	doc, _ := leaf.Decode(mustJSON(body))

	out, _ := doc.(map[string]any)
	if mech, ok := leaf.Dig(out, "security.sasl.mechanism").(map[string]any); ok {
		kind, _ := mech["type"].(string)
		delete(mech, secretField[kind])
	}

	return out
}

func mustJSON(v any) []byte {
	data, _ := json.Marshal(v)

	return data
}

// covers reports whether got holds want: every key of a wanted object with
// the same value (recursively), lists of the same length (lists of texts
// or numbers in any order), equal scalars. A masked string read back
// counts as equal; an empty wanted text, list or object counts as equal to
// an absent one.
func covers(want, got any) bool {
	if got == nil && empty(want) {
		return true
	}

	switch w := want.(type) {
	case map[string]any:
		g, ok := got.(map[string]any)

		return ok && coversObject(w, g)
	case []any:
		g, ok := got.([]any)

		return ok && coversList(w, g)
	}

	if s, ok := got.(string); ok && redact.ContainsMask(s) {
		return true
	}

	return leaf.Same(want, got)
}

func coversObject(want, got map[string]any) bool {
	for k, v := range want {
		if !covers(v, got[k]) {
			return false
		}
	}

	return true
}

func coversList(want, got []any) bool {
	if len(got) != len(want) {
		return false
	}

	if a, b := scalarTexts(want), scalarTexts(got); a != nil && b != nil {
		return slices.Equal(a, b)
	}

	for i := range want {
		if !covers(want[i], got[i]) {
			return false
		}
	}

	return true
}

// empty is "", [] or {} (not null: a null security block must read back
// absent, which covers checks as got == nil == want).
func empty(v any) bool {
	switch x := v.(type) {
	case string:
		return x == ""
	case []any:
		return len(x) == 0
	case map[string]any:
		return len(x) == 0
	}

	return false
}

// scalarTexts is a sorted copy of a list of texts or numbers, or nil when
// an element is an object or a list.
func scalarTexts(list []any) []string {
	out := make([]string, 0, len(list))

	for _, x := range list {
		switch x.(type) {
		case map[string]any, []any:
			return nil
		}

		out = append(out, string(mustJSON(x)))
	}

	slices.Sort(out)

	return out
}

func newConnectionUpdateCmd(f *factory.Factory) *cobra.Command {
	var (
		opts        aicmd.ConfirmOpts
		file        string
		secretStdin bool
	)

	cmd := &cobra.Command{
		Use:   "update <id>",
		Short: "Update an ESM connection",
		Long: "Update a connection: the file's top-level fields replace the current ones (GET, merge, PUT). The " +
			"server never returns the SASL secret and keeps the stored one when the security block is sent back " +
			"without it; pass --secret-stdin only to replace it. \"security\": null removes the credentials. The " +
			"plan is dangerous when a credential is replaced (--secret-stdin, a changed or removed security block) " +
			"or when the target changes while the connection stores credentials. An unknown field, " +
			"or a value read back masked, is refused before any change (exit 2). Nothing is sent when the merge " +
			"changes nothing.",
		Example: `  gctl ai esm connection update <id> -f patch.json --dry-run
  printf '%s\n' "$SASL_PASSWORD" | gctl ai esm connection update <id> -f security.json --secret-stdin --confirm <token>`,
		Args: aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			patch, err := connectionBody(f, file, secretStdin)
			if err != nil {
				return err
			}

			if err = leaf.RefuseUnknown(patch, connectionFields, connectionReadOnlyFields); err != nil {
				return err
			}

			before, err := f.AI().GetESMConnection(id)
			if err != nil {
				return err
			}

			current := leaf.Observed(before, connectionFields...)
			desired := leaf.Merge(current, leaf.Pick(patch, connectionFields...))

			tier, notes := cmdmeta.TierWrite, ConnectionEscalations(current, desired, secretStdin)
			if len(notes) > 0 {
				tier = cmdmeta.TierDangerous
			}

			if desired["security"] != nil && storesSecret(before) && !secretStdin {
				notes = append(notes, "the stored SASL secret is not sent: the server keeps it when the security block comes back without it")
			}

			m := leaf.Mutation{
				Cmd: c, Opts: opts, Tier: tier, Notes: notes, Body: desired,
				Items: []aicmd.PlanItem{leaf.Item("update", http.MethodPut, connectionsPath+"/"+id, "esm-connection", id, desired, before)},
				Do: func() (aicmd.Action, error) {
					if _, err := f.AI().UpdateESMConnection(id, desired); err != nil {
						return aicmd.Action{}, err
					}

					return connectionReadBack(f, id, desired, "updated")
				},
			}

			if leaf.Same(current, desired) {
				return leaf.Unchanged(f, m, aicmd.Action{ID: id, Fields: leaf.Observed(before, "name")})
			}

			return leaf.Run(f, m)
		},
	}

	connectionWriteFlags(cmd, &file, &secretStdin)
	cmdmeta.SecurityRelevant(cmd)
	cmdmeta.Idempotent(cmd, true)

	return leaf.MarkWrite(cmd, cmdmeta.TierDangerous, &opts)
}

func newConnectionDeleteCmd(f *factory.Factory) *cobra.Command {
	var opts aicmd.ConfirmOpts

	cmd := &cobra.Command{
		Use:     "delete <id>",
		Short:   "Delete an ESM connection",
		Long:    "Delete a Kafka explorer connection. Dangerous: it needs the confirm token of its plan.",
		Example: `  gctl ai esm connection delete <id> --dry-run`,
		Args:    aicmd.ExactArgs("id"),
		RunE: func(c *cobra.Command, args []string) error {
			id := args[0]

			before, err := f.AI().GetESMConnection(id)
			if err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierDangerous,
				Items: []aicmd.PlanItem{leaf.Item("delete", http.MethodDelete, connectionsPath+"/"+id, "esm-connection", id, nil, before)},
				Do: func() (aicmd.Action, error) {
					if err := f.AI().DeleteESMConnection(id); err != nil {
						return aicmd.Action{}, err
					}

					return leaf.ConfirmGone(func() ([]byte, error) { return f.AI().GetESMConnection(id) }, "connection", id)
				},
			})
		},
	}

	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return leaf.MarkDangerous(cmd, &opts)
}

func newConnectionTestCmd(f *factory.Factory) *cobra.Command {
	var (
		opts        aicmd.ConfirmOpts
		file        string
		secretStdin bool
	)

	cmd := &cobra.Command{
		Use:   "test",
		Short: "Test an ESM connection without saving it",
		Long: "Test a connection draft ({target, security?}): the server connects to the target and describes the " +
			"cluster, saving nothing. A write tier, because the server makes an outbound connection (07 T8).",
		Example: `  printf '%s\n' "$SASL_PASSWORD" | gctl ai esm connection test -f draft.json --secret-stdin`,
		Args:    aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			body, err := connectionBody(f, file, secretStdin)
			if err != nil {
				return err
			}

			return leaf.Run(f, leaf.Mutation{
				Cmd: c, Opts: opts, Tier: cmdmeta.TierWrite, Body: body,
				Items: []aicmd.PlanItem{leaf.Item("test", http.MethodPost, connectionsPath+"/_test", "esm-connection", "", body, nil)},
				Notes: []string{"the server connects to the target; nothing is saved"},
				Do: func() (aicmd.Action, error) {
					data, err := f.AI().TestESMConnection(body)
					if err != nil {
						return aicmd.Action{}, err
					}

					doc, _ := leaf.Decode(data)
					fields, _ := doc.(map[string]any)

					return aicmd.Action{Status: "reachable", Fields: fields}, nil
				},
			})
		},
	}

	connectionWriteFlags(cmd, &file, &secretStdin)

	return leaf.MarkWrite(cmd, cmdmeta.TierWrite, &opts)
}
