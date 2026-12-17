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

package edge

import (
	"encoding/json"
	"fmt"
	"reflect"
	"slices"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/aileaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// lockedURLKeys lock after the first save (07 §5.1): apply refuses to change
// them.
var lockedURLKeys = []string{"gatewayUrl", "reactorUrl"}

// callbackPortKey is saved only by PUT {EDGE}/configuration/urls: the
// whole-document request (EdgeConfigurationRequest) has no such field, so
// the server would drop it silently.
const callbackPortKey = "signInCallbackPort"

// bodyShape is the request DTO of one PUT route of edge 3.0.1 (read from the
// module's JAX-RS resource and DTO classes, 07 §5.1 O-9): the keys the
// server reads and the keys it requires (@NotNull / @NotBlank). The server
// ignores an unknown key, so the client refuses one (exit 2) rather than
// report a change that is never saved.
type bodyShape struct {
	allowed  []string
	required []string
}

// putShapes is keyed by --section ("" is the whole document).
var putShapes = map[string]bodyShape{
	"":          {allowed: []string{"gatewayUrl", "reactorUrl", "proxy", "shadowAi"}, required: []string{"proxy", "shadowAi"}},
	"proxy":     {allowed: []string{"apps", "dnsDomains", "routes"}},
	"shadow-ai": {allowed: []string{"domains", "reportInterval"}, required: []string{"domains", "reportInterval"}},
	"urls":      {allowed: []string{"gatewayUrl", "reactorUrl", callbackPortKey}},
}

// checkShape refuses a PUT body with a key the route's DTO does not read, or
// without a key it requires.
func checkShape(section string, body any) error {
	shape := putShapes[section]

	m, ok := body.(map[string]any)
	if !ok {
		return clierr.Usage("the %s body must be a JSON object", sectionName(section))
	}

	for k := range m {
		if !slices.Contains(shape.allowed, k) {
			return clierr.Usage("the %s body has an unknown key %q: the server would ignore it", sectionName(section), clierr.Sanitize(k)).
				WithHint("allowed keys: " + strings.Join(shape.allowed, ", "))
		}
	}

	for _, k := range shape.required {
		if v, has := m[k]; !has || v == nil {
			return clierr.Usage("the %s body needs %s", sectionName(section), k)
		}
	}

	return nil
}

// isPort reports whether a decoded JSON value is an integer port number.
func isPort(v any) bool {
	var f float64

	switch n := v.(type) {
	case float64:
		f = n
	case json.Number:
		i, err := n.Int64()
		if err != nil {
			return false
		}

		f = float64(i)
	default:
		return false
	}

	return f == float64(int(f)) && f >= 1 && f <= 65535
}

func sectionName(section string) string {
	if section == "" {
		return "configuration"
	}

	return "--section " + section
}

func newConfigGroup(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("config", "Inspect, validate or replace the edge configuration")
	aicmd.ROHelp(cmd, "Inspect or validate the edge configuration", "")

	cmd.AddCommand(read(f, "get", "Show the edge configuration (secrets redacted)",
		"Show the whole edge configuration: gatewayUrl, reactorUrl, proxy {apps, dnsDomains, routes} and "+
			"shadowAi (GET {EDGE}/configuration). The output is a valid input for 'edge config apply -f'.",
		"  gctl ai edge config get -o json > edge.json", aicmd.NoArgs,
		func(svc gamma.Service, _ []string) ([]byte, error) { return svc.EdgeConfiguration() }),
		newConfigValidateCmd(f), newConfigApplyCmd(f))

	return cmd
}

func newConfigValidateCmd(f *factory.Factory) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "validate",
		Short: "Validate the edge configuration",
		Long: "Validate the deployed edge configuration (GET {EDGE}/configuration/validation), or a draft with -f " +
			"(POST {EDGE}/configuration/_validate, nothing is saved). The draft may be a whole configuration or its " +
			"proxy section. Exit 10 when a check has severity FAIL and status NOT_MET; NOT_APPLICABLE is never a " +
			"failure.",
		Example: "  gctl ai edge config validate\n  gctl ai edge config validate -f edge.json -o json",
		Args:    aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			svc, err := aileaf.Service(f)
			if err != nil {
				return err
			}

			var data []byte

			if file == "" {
				data, err = svc.EdgeValidation()
			} else {
				var doc map[string]any
				if doc, err = aileaf.ReadJSONObject(f, file); err != nil {
					return err
				}

				data, err = svc.EdgeValidateDraft(proxySection(doc))
			}

			if err != nil {
				return err
			}

			return printValidation(f, data)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Validate this draft (a whole configuration or its proxy section; - for stdin)")
	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// proxySection returns the proxy section of a whole configuration, or the
// document itself when it already is a proxy section (SB-EDGE-2).
func proxySection(doc map[string]any) any {
	if p, ok := doc["proxy"]; ok {
		return p
	}

	return doc
}

// printValidation prints a validation document and exits 10 on a failure.
func printValidation(f *factory.Factory, data []byte) error {
	outcomes, err := gamma.EdgeOutcomes(data)
	if err != nil {
		return err
	}

	failures, err := gamma.EdgeFailures(data)
	if err != nil {
		return err
	}

	p := aicmd.NewPrinter(f)

	switch p.Format() {
	case printer.FormatJSON, printer.FormatYAML:
		if err := aileaf.PrintObject(f, data); err != nil {
			return err
		}
	case printer.FormatID:
		return clierr.Usage("-o id is not supported by edge config validate: outcomes have no id").
			WithHint("use -o table, json or yaml")
	default:
		items := make([]json.RawMessage, 0, len(outcomes))

		for _, o := range outcomes {
			raw, _ := json.Marshal(o)
			items = append(items, raw)
		}

		cols := []aicmd.Column{
			aileaf.Col("APP", "app"), aileaf.Col("ROUTE", "route"), aileaf.Col("CHECK", "check"),
			aileaf.Col("SEVERITY", "severity"), aileaf.Col("STATUS", "status"),
		}
		if err := aicmd.PrintList(f, aicmd.NewListEnvelope(items, 1, len(items), len(items), false), cols); err != nil {
			return err
		}
	}

	if len(failures) > 0 {
		return clierr.Findings("%d edge route check(s) fail (severity FAIL, status NOT_MET)", len(failures)).
			WithHint("fix the routes, then run 'gctl ai edge config validate' again")
	}

	return nil
}

type applyOpts struct {
	confirm aicmd.ConfirmOpts
	file    string
	section string
}

func newConfigApplyCmd(f *factory.Factory) *cobra.Command {
	opts := &applyOpts{}

	cmd := &cobra.Command{
		Use:   "apply",
		Short: "Replace the edge configuration from a file",
		Long: "Replace the whole edge configuration (PUT {EDGE}/configuration), or one section with --section " +
			"proxy|shadow-ai|urls (PUT {EDGE}/configuration/<section>), from a JSON file. The command reads the " +
			"current configuration, refuses any change to gatewayUrl or reactorUrl (they lock after the first save; " +
			"exit 2, nothing sent), always validates the proxy section first (POST {EDGE}/configuration/_validate, " +
			"nothing saved; exit 10 on a FAIL/NOT_MET check), then prints a plan. An unchanged file is a no-op with " +
			"no PUT. This replaces an environment-wide singleton, so it is dangerous: confirm with --confirm <token> " +
			"from --dry-run (or --yes on a terminal). After the PUT it reads the configuration back and exits 6 if it " +
			"differs from the file.",
		Example: "  gctl ai edge config get -o json > edge.json\n" +
			"  gctl ai edge config apply -f edge.json --dry-run -o json\n" +
			"  gctl ai edge config apply -f edge.json --confirm <token>\n" +
			"  gctl ai edge config apply -f shadow-ai.json --section shadow-ai --dry-run",
		Args: aicmd.NoArgs,
		RunE: func(c *cobra.Command, _ []string) error {
			return runApply(f, c, opts)
		},
	}

	cmd.Flags().StringVarP(&opts.file, "file", "f", "", "The configuration (or section) to apply, as JSON; - for stdin")
	cmd.Flags().StringVar(&opts.section, "section", "", "Replace only this section: proxy, shadow-ai or urls")
	cmdmeta.FlagEnum(cmd, "section", "proxy", "shadow-ai", "urls")
	aicmd.AddConfirmFlags(cmd, &opts.confirm)
	cmdmeta.MarkDangerous(cmd, cmdmeta.DryRunServer)
	cmdmeta.Idempotent(cmd, true)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	cmdmeta.VerifiedOn(cmd, cmdmeta.VerifiedScratch) // drift check: proved on the scratch stack (07 P1b-8)

	return cmd
}

// currentConfiguration reads the stored edge configuration (decoded and raw).
// A 404 on a whole-
// document apply means the environment has none yet (first is true, cur is
// empty); with --section it is exit 5 with a hint, because a section has
// nothing to merge into.
func currentConfiguration(svc gamma.Service, section string) (map[string]any, []byte, bool, error) {
	curRaw, err := svc.EdgeConfiguration()
	if err != nil {
		if clierr.Classify(err).Code != clierr.CodeNotFound {
			return nil, nil, false, err
		}

		if section != "" {
			return nil, nil, false, clierr.NotFound("no edge configuration exists yet, so there is no %s section to replace", section).
				WithHint("apply the whole configuration first: gctl ai edge config apply -f edge.json --dry-run")
		}

		return map[string]any{}, nil, true, nil
	}

	curAny, err := aileaf.Decode(curRaw)
	if err != nil {
		return nil, nil, false, err
	}

	cur, _ := curAny.(map[string]any)
	if cur == nil {
		cur = map[string]any{}
	}

	return cur, curRaw, false, nil
}

//nolint:gocognit,gocyclo,cyclop,funlen // one linear plan → confirm → write → read-back sequence
func runApply(f *factory.Factory, c *cobra.Command, opts *applyOpts) error {
	if opts.section != "" {
		if err := aileaf.StringFlagEnum("section", opts.section, []string{"proxy", "shadow-ai", "urls"}); err != nil {
			return err
		}
	}

	file, err := aileaf.ReadJSONObject(f, opts.file)
	if err != nil {
		return err
	}

	// SEC-02 §4 substring rule: 'edge config get' masks in place (userinfo,
	// "Bearer ********", "?token=********"), so any string or key holding
	// the mask anywhere is refused.
	if p := aileaf.MaskedPath(file); p != "" {
		return aileaf.MaskedValueError(p, "edit the file and put the real values back, or drop the masked fields")
	}

	svc, err := aileaf.Service(f)
	if err != nil {
		return err
	}

	// A fresh environment has no edge configuration yet (GET answers 404):
	// the first whole-document save creates it. A section needs an
	// existing configuration to merge into.
	cur, curRaw, first, err := currentConfiguration(svc, opts.section)
	if err != nil {
		return err
	}

	intended, body, err := buildIntended(cur, file, opts.section)
	if err != nil {
		return err
	}

	// A locked URL the file omits comes from the redacted GET: it may read
	// back masked.
	if p := aileaf.MaskedPath(body); p != "" {
		return aileaf.MaskedValueError(p, "the current configuration reads back masked there: set the real value in the file")
	}

	if serr := checkShape(opts.section, body); serr != nil {
		return serr
	}

	if lerr := checkURLLock(cur, intended); lerr != nil {
		return lerr
	}

	// Pre-flight: the proxy section is always validated, nothing is saved.
	validated := false

	if opts.section == "" || opts.section == "proxy" {
		if proxy, ok := intended["proxy"]; ok && proxy != nil {
			vdata, verr := svc.EdgeValidateDraft(proxy)
			if verr != nil {
				return verr
			}

			failures, ferr := gamma.EdgeFailures(vdata)
			if ferr != nil {
				return ferr
			}

			validated = true

			if len(failures) > 0 {
				return clierr.Findings("the draft fails %d edge route check(s) (severity FAIL, status NOT_MET); nothing was saved", len(failures)).
					WithHint("run 'gctl ai edge config validate -f <file>' to see the failing checks")
			}
		}
	}

	changed := changedKeys(cur, intended)

	path := "{EDGE}/configuration"
	if opts.section != "" {
		path += "/" + opts.section
	}

	plan := aileaf.NewPlan(f, c, cmdmeta.TierDangerous)
	if first {
		plan.Note("no edge configuration exists yet: this is its first save (gatewayUrl and reactorUrl lock after it)")
	}

	if validated {
		plan.Note("the proxy section passed POST {EDGE}/configuration/_validate (nothing saved)")
	}

	if len(changed) == 0 {
		plan.Note("no change: the file equals the current configuration, no PUT is sent")

		if opts.confirm.DryRun {
			_, cerr := aicmd.Confirm(f, opts.confirm, plan)

			return cerr
		}

		return aicmd.PrintAction(f, aicmd.Action{ID: "edge-configuration", Status: "unchanged", Target: targetPtr(f),
			Fields: map[string]any{"changedSections": []string{}}})
	}

	plan.Add(aicmd.PlanItem{
		Action: "replace", Method: "PUT", Path: path, Kind: "EdgeConfiguration",
		Description:  "changes " + strings.Join(changed, ", "),
		BeforeDigest: aicmd.BeforeDigest(curRaw), BodyDigest: aicmd.BodyDigest(body),
	})
	plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{EDGE}/configuration"})
	plan.Add(aicmd.PlanItem{Action: "read-back", Method: "GET", Path: "{EDGE}/configuration/validation"})

	proceed, err := aicmd.Confirm(f, opts.confirm, plan)
	if !proceed || err != nil {
		return err
	}

	if _, werr := svc.EdgeSaveConfiguration(opts.section, body); werr != nil {
		return werr
	}

	afterRaw, err := svc.EdgeConfiguration()
	if err != nil {
		return err
	}

	afterAny, err := aileaf.Decode(afterRaw)
	if err != nil {
		return err
	}

	after, _ := afterAny.(map[string]any)
	if diff := changedKeysOf(after, intended, changed); len(diff) > 0 {
		return aileaf.ReadBackMismatch("the saved configuration differs in " + strings.Join(diff, ", "))
	}

	failing := 0

	if vdata, verr := svc.EdgeValidation(); verr == nil {
		if fs, ferr := gamma.EdgeFailures(vdata); ferr == nil {
			failing = len(fs)
		}
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: "edge-configuration", Status: "applied", Target: targetPtr(f),
		Fields: map[string]any{"changedSections": changed, "failingChecks": failing}})
}

func targetPtr(f *factory.Factory) *aicmd.Target {
	t := aicmd.TargetOf(f)

	return &t
}

// buildIntended returns the whole configuration after the apply and the PUT
// body. Whole mode keeps the locked URLs when the file omits them.
func buildIntended(cur, file map[string]any, section string) (map[string]any, any, error) {
	intended := make(map[string]any, len(cur))
	for k, v := range cur {
		intended[k] = v
	}

	switch section {
	case "":
		return wholeIntended(cur, file)
	case "urls":
		body, err := urlsBody(file)
		if err != nil {
			return nil, nil, err
		}

		for k, v := range body {
			intended[k] = v
		}

		return intended, body, nil
	default:
		key := gamma.EdgeConfigSections[section]

		body := any(file)
		if sub, ok := file[key]; ok {
			body = sub
		}

		intended[key] = body

		return intended, body, nil
	}
}

// wholeIntended is buildIntended for the whole document. The whole-document
// PUT cannot save the callback port: an equal value is dropped from the
// body, another one is refused; the intended state keeps the current port.
func wholeIntended(cur, file map[string]any) (map[string]any, any, error) {
	doc := wholeDocument(cur, file)

	if v, has := doc[callbackPortKey]; has {
		if !reflect.DeepEqual(canonical(v), canonical(cur[callbackPortKey])) {
			return nil, nil, clierr.Usage("%s is saved only by --section urls", callbackPortKey).
				WithHint("apply it with 'gctl ai edge config apply --section urls', or keep the current value")
		}

		delete(doc, callbackPortKey)
	}

	whole := make(map[string]any, len(doc)+1)
	for k, v := range doc {
		whole[k] = v
	}

	if v, has := cur[callbackPortKey]; has {
		whole[callbackPortKey] = v
	}

	return whole, doc, nil
}

// urlsBody is the PUT body of --section urls: the URL keys and the callback
// port of the file. The file may be a whole document (its proxy and
// shadowAi are not part of this section); any other key would be dropped
// silently by the server, so it is refused.
func urlsBody(file map[string]any) (map[string]any, error) {
	body := map[string]any{}

	for _, k := range putShapes["urls"].allowed {
		if v, ok := file[k]; ok {
			body[k] = v
		}
	}

	if len(body) == 0 {
		return nil, clierr.Usage("--section urls needs gatewayUrl, reactorUrl or %s in the file", callbackPortKey)
	}

	for k := range file {
		if _, inBody := body[k]; !inBody && k != "proxy" && k != "shadowAi" {
			return nil, clierr.Usage("the --section urls file has an unknown key %q: the server would ignore it", clierr.Sanitize(k)).
				WithHint("allowed keys: " + strings.Join(putShapes["urls"].allowed, ", "))
		}
	}

	if v, ok := body[callbackPortKey]; ok && !isPort(v) {
		return nil, clierr.Usage("%s must be a port number (1-65535)", callbackPortKey)
	}

	return body, nil
}

// wholeDocument is the file with the locked URLs of cur filled in when the
// file omits them.
func wholeDocument(cur, file map[string]any) map[string]any {
	doc := make(map[string]any, len(file))
	for k, v := range file {
		doc[k] = v
	}

	for _, k := range lockedURLKeys {
		_, inFile := doc[k]
		if v, has := cur[k]; has && !inFile {
			doc[k] = v
		}
	}

	return doc
}

// checkURLLock refuses a change to a locked URL that is already set.
func checkURLLock(cur, intended map[string]any) error {
	for _, k := range lockedURLKeys {
		was, _ := cur[k].(string)
		if was == "" {
			continue
		}

		if !reflect.DeepEqual(canonical(cur[k]), canonical(intended[k])) {
			return clierr.Usage("the file changes %s, which is locked after the first save", k).
				WithHint("keep " + k + " as 'gctl ai edge config get' shows it, or drop it from the file")
		}
	}

	return nil
}

// changedKeys lists the top-level keys whose value differs, sorted.
func changedKeys(cur, intended map[string]any) []string {
	keys := map[string]bool{}
	for k := range cur {
		keys[k] = true
	}

	for k := range intended {
		keys[k] = true
	}

	all := make([]string, 0, len(keys))
	for k := range keys {
		all = append(all, k)
	}

	return changedKeysOf(cur, intended, all)
}

func changedKeysOf(a, b map[string]any, keys []string) []string {
	out := []string{}

	for _, k := range keys {
		if !reflect.DeepEqual(canonical(a[k]), canonical(b[k])) {
			out = append(out, k)
		}
	}

	sort.Strings(out)

	return out
}

// canonical normalises a decoded value so equal JSON compares equal.
func canonical(v any) any {
	data, err := json.Marshal(v)
	if err != nil {
		return fmt.Sprint(v)
	}

	var out any
	_ = json.Unmarshal(data, &out)

	return out
}
