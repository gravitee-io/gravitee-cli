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

package apply

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// ConsoleLists are the module list reads a bulk export walks (redacted,
// every page). gamma.Service implements it.
type ConsoleLists interface {
	ListAuthProfiles(opts gamma.ListOpts) (gamma.Page, error)
	ListProviders(opts gamma.ListOpts) (gamma.Page, error)
	ListAuthzEntities(opts gamma.ListOpts, filter gamma.AuthzEntityFilter) (gamma.Page, error)
	ListAuthzPolicies(opts gamma.ListOpts, status string) (gamma.Page, error)
	ListMCPServers(opts gamma.ListOpts) (gamma.Page, error)
	ListGuardrails(opts gamma.ListOpts) (gamma.Page, error)
	ListWorkflowTools(opts gamma.ListOpts) (gamma.Page, error)
}

// Skipped is an object, or a whole kind (no ID), that a bulk export left
// out, and why.
type Skipped struct {
	Kind   string `json:"kind"`
	ID     string `json:"id,omitempty"`
	Name   string `json:"name,omitempty"`
	Reason string `json:"reason"`
	// WholeKind marks a kind the export never walks (the same on every
	// run), as opposed to an object or a list it could not read this time.
	WholeKind bool `json:"wholeKind,omitempty"`
}

// BundleItem is one exported object of a bulk export: its export, its
// source id and name, and the file it goes to (folder/name.yaml).
type BundleItem struct {
	X    *Export
	ID   string
	Name string
	File string
}

// Bundle is the result of a bulk export, items in apply order.
type Bundle struct {
	Items   []*BundleItem
	Skipped []Skipped
}

// Placeholder is a SECRET_ variable an exported object reads. JSON marks a
// variable that holds a whole object as JSON (an AuthProfile's credentials),
// not a plain string.
type Placeholder struct {
	Env  string `json:"env"`
	Kind string `json:"kind"`
	Key  string `json:"key"`
	Path string `json:"path"`
	File string `json:"file"`
	JSON bool   `json:"json,omitempty"`
}

// Placeholders lists every SECRET_ variable of the bundle, sorted.
func (b *Bundle) Placeholders() []Placeholder {
	var out []Placeholder

	for _, it := range b.Items {
		walkValueFrom(it.X.Body, "", func(path string, vf map[string]any) {
			if env, _ := vf["env"].(string); strings.HasPrefix(env, PlaceholderPrefix) {
				out = append(out, Placeholder{Env: env, Kind: it.X.Kind, Key: it.X.Key, Path: path, File: it.File,
					JSON: wholeSecretField(it.X.Kind, path)})
			}
		})
	}

	sort.Slice(out, func(i, j int) bool { return out[i].Env < out[j].Env })

	return out
}

// wholeSecretField reports whether path is a secret field of a reconcile
// kind taken whole from one valueFrom: its value is the object as JSON.
func wholeSecretField(kind, path string) bool {
	if rk := reconcileKindByName(kind); rk != nil {
		for _, f := range rk.SecretFields {
			if path == "/"+f {
				return true
			}
		}
	}

	return false
}

// unwalkedKinds are the Automation kinds a bulk export does not walk, and
// why; the rest of automation.Kinds are walked.
var unwalkedKinds = map[string]string{
	"McpProxy":         "MCP proxies are exported as the ApiV4Definition of their v4 API",
	"ApiDocumentation": "an API's pages are part of its ApiV4Definition export",
	"ApiLink":          "not walked: export one with 'gctl ai export ApiLink <hrid> --parent <apiHrid>'",
}

// consoleOnly are console objects with no declarative kind.
var consoleOnly = []Skipped{
	{Kind: "Credential", Reason: "no declarative kind: re-create AI credentials with 'gctl ai credential create'", WholeKind: true},
	{Kind: "CatalogSource", Reason: "no declarative kind: use " + automation.ImperativeHint("CatalogSource"), WholeKind: true},
	{Kind: "Agent", Reason: "no declarative kind: use " + automation.ImperativeHint("Agent"), WholeKind: true},
	{Kind: "ApprovalRule", Reason: "no declarative kind: use " + automation.ImperativeHint("ApprovalRule"), WholeKind: true},
}

// walk is one step of a bulk export: a kind, its folder, and how to read
// its objects.
type walk struct {
	run  func(w *walker)
	kind string
}

// walker holds a bulk export in progress.
type walker struct {
	auto   automation.Client
	lists  ConsoleLists
	refs   *consoleRefs
	out    *Bundle
	keys   map[string]bool // kind/key already exported
	files  map[string]bool
	envs   map[string]bool // SECRET_ placeholders already read
	apiIDs []string
}

// ExportAll walks every kind a bulk export supports, in apply order, and
// exports each object it can read; it never stops on one object's error
// but records it as skipped. Console applications, APIs and subscriptions
// come from the management API, the rest from the module lists.
func ExportAll(auto automation.Client, lists ConsoleLists) *Bundle {
	w := &walker{auto: auto, lists: lists, refs: newConsoleRefs(auto), out: &Bundle{},
		keys: map[string]bool{}, files: map[string]bool{}, envs: map[string]bool{}}
	w.refs.offline = true

	for _, step := range []walk{
		{kind: "AuthProfile", run: (*walker).authProfiles},
		{kind: "Provider", run: func(w *walker) { w.moduleList("Provider", "provider", w.lists.ListProviders) }},
		{kind: "Application", run: (*walker).applications},
		{kind: "AuthzEntity", run: (*walker).authzEntities},
		{kind: "AuthzPolicy", run: (*walker).authzPolicies},
		{kind: "CatalogMcpServer", run: (*walker).catalogServers},
		{kind: "Guardrail", run: func(w *walker) { w.moduleList("Guardrail", "guardrail", w.lists.ListGuardrails) }},
		{kind: "ApiV4Definition", run: (*walker).apis},
		{kind: "WorkflowTool", run: func(w *walker) { w.moduleList("WorkflowTool", "workflow-tool", w.lists.ListWorkflowTools) }},
		{kind: "Subscription", run: (*walker).subscriptions},
		{kind: "EdgeConfiguration", run: (*walker).edge},
	} {
		step.run(w)
	}

	for _, k := range automation.Kinds {
		if walked(k.Name) {
			continue
		}

		reason := unwalkedKinds[k.Name]
		if reason == "" {
			reason = "not walked: the Automation API cannot list it; export one with 'gctl ai export " + k.Name + " <hrid>'"
		}

		w.out.Skipped = append(w.out.Skipped, Skipped{Kind: k.Name, Reason: reason, WholeKind: true})
	}

	w.out.Skipped = append(w.out.Skipped, consoleOnly...)

	return w.out
}

// walked reports whether ExportAll walks kind.
func walked(kind string) bool {
	return contains([]string{"Application", "AuthzEntity", "AuthzPolicy", "CatalogMcpServer", "ApiV4Definition",
		"Subscription"}, kind)
}

// skip records one object the export left out.
func (w *walker) skip(kind, id, name string, err error) {
	reason := clierr.Classify(err).Message
	if reason == "" {
		reason = "the object could not be read"
	}

	w.out.Skipped = append(w.out.Skipped, Skipped{Kind: kind, ID: redact.Sanitize(id), Name: redact.Sanitize(name),
		Reason: redact.Sanitize(reason)})
}

// listFailed records a kind whose list could not be read.
func (w *walker) listFailed(kind string, err error) {
	w.skip(kind, "", "", fmt.Errorf("the list could not be read: %s", clierr.Classify(err).Message))
}

// add files an export under its kind's folder. A derived key another object
// of the kind already uses gets the source id's first characters, through
// redo (which exports again with that hrid); a natural key that is taken
// cannot change and the object is skipped.
// It returns the export it filed, or nil.
func (w *walker) add(id, name string, x *Export, redo func(hrid string) (*Export, error)) *Export {
	if w.keys[exportKey(x)] {
		if redo == nil {
			w.skip(x.Kind, id, name, fmt.Errorf("another %s is keyed %q (its natural key): only the first one is exported",
				x.Kind, redact.Sanitize(x.Key)))

			return nil
		}

		again, err := redo(x.Key + "-" + shortID(id))
		if err != nil {
			w.skip(x.Kind, id, name, err)

			return nil
		}

		x = again
	}

	w.keys[exportKey(x)] = true
	w.uniquePlaceholders(x)

	base := x.Key
	if p := str(x.Body, "apiHrid"); x.Kind == "Subscription" && p != "" {
		base = p + "--" + x.Key
	}

	file := kindFolder(x.Kind) + "/" + hridWithPrefix(base, "object")
	for n := 2; w.files[file+".yaml"]; n++ {
		file = kindFolder(x.Kind) + "/" + hridWithPrefix(base, "object") + "-" + itoa(n)
	}

	w.files[file+".yaml"] = true
	w.out.Items = append(w.out.Items, &BundleItem{X: x, ID: id, Name: name, File: file + ".yaml"})

	return x
}

// uniquePlaceholders renames a SECRET_ placeholder of x that an earlier
// object already reads: two hrids that differ only in '.', '_', '-' or case
// (grok.proxy, grok_proxy) name the same variable once sanitised, and apply
// refuses a variable that feeds two objects. The new name ends with a hash
// of the object's kind and key.
func (w *walker) uniquePlaceholders(x *Export) {
	renamed := map[string]string{}

	walkValueFrom(x.Body, "", func(_ string, vf map[string]any) {
		env, _ := vf["env"].(string)
		if !strings.HasPrefix(env, PlaceholderPrefix) {
			return
		}

		if w.envs[env] {
			if renamed[env] == "" {
				renamed[env] = placeholderSuffix(env, exportKey(x))
			}

			env = renamed[env]
			vf["env"] = env
		}

		w.envs[env] = true
	})

	if len(renamed) == 0 {
		return
	}

	olds := make([]string, 0, len(renamed))
	for old := range renamed {
		olds = append(olds, old)
	}

	sort.Strings(olds)

	var names []string

	for _, old := range olds {
		for i, warning := range x.Warnings {
			x.Warnings[i] = strings.ReplaceAll(warning, old, renamed[old])
		}

		names = append(names, renamed[old])
	}

	x.Warnings = append(x.Warnings, "another object's placeholder has the same name once sanitised, so this object reads "+
		strings.Join(names, ", "))
}

// placeholderSuffix ends env with a hash of key, within maxEnvName.
func placeholderSuffix(env, key string) string {
	sum := sha256.Sum256([]byte(key))
	if len(env) > maxEnvName-9 {
		env = strings.TrimRight(env[:maxEnvName-9], "_")
	}

	return env + "_" + strings.ToUpper(hex.EncodeToString(sum[:4]))
}

// exportKey identifies an export within the bundle: a Subscription's hrid
// is unique within its API only.
func exportKey(x *Export) string {
	return x.Kind + "/" + str(x.Body, "apiHrid") + "/" + x.Key
}

// shortID is the first characters of a source id, for a unique hrid.
func shortID(id string) string {
	h := hridFrom(id)
	if len(h) > 8 {
		h = strings.Trim(h[:8], "-_.")
	}

	if h == "" {
		h = "x"
	}

	return h
}

// kindFolder is the folder of a kind: its apply rank and its name, e.g.
// 05-application, so the folders sort in apply order.
func kindFolder(kind string) string {
	rank := 0
	if k := automation.KindByName(kind); k != nil {
		rank = k.Rank
	} else if rk := reconcileKindByName(kind); rk != nil {
		rank = rk.Rank
	}

	return fmt.Sprintf("%02d-%s", rank, strings.ToLower(camelCase.ReplaceAllString(kind, "${1}-${2}")))
}

// items decodes the items of a page, and records a truncated list.
func (w *walker) items(kind string, page gamma.Page) []map[string]any {
	if page.Truncated {
		w.out.Skipped = append(w.out.Skipped, Skipped{Kind: kind,
			Reason: fmt.Sprintf("the list stopped at %d items: the rest is not exported", len(page.Items))})
	}

	out := make([]map[string]any, 0, len(page.Items))
	for _, raw := range page.Items {
		out = append(out, decodeObject(raw))
	}

	return out
}

func (w *walker) authProfiles() {
	page, err := w.lists.ListAuthProfiles(gamma.ListOpts{All: true})
	if err != nil {
		w.listFailed("AuthProfile", err)

		return
	}

	for _, it := range w.items("AuthProfile", page) {
		x, err := ExportObject(w.auto, "AuthProfile", "", str(it, "name"))
		if err != nil {
			w.skip("AuthProfile", str(it, "id"), str(it, "name"), err)

			continue
		}

		w.add(str(it, "id"), str(it, "name"), x, nil)
	}
}

// moduleList exports every object of a module list through --from-console.
func (w *walker) moduleList(kind, typ string, list func(gamma.ListOpts) (gamma.Page, error)) {
	page, err := list(gamma.ListOpts{All: true})
	if err != nil {
		w.listFailed(kind, err)

		return
	}

	for _, it := range w.items(kind, page) {
		id, name := str(it, "id"), str(it, "name")

		x, err := FromConsole(w.auto, typ, "", id, "")
		if err != nil {
			w.skip(kind, id, name, err)

			continue
		}

		w.add(id, name, x, nil)
	}
}

func (w *walker) applications() {
	items, err := w.mgmtList(w.auto.REST().V1().Lit("applications", "_paged"), "size", v1PageCount)
	if err != nil {
		w.listFailed("Application", err)

		return
	}

	for _, it := range items {
		id, name := str(it, "id"), str(it, "name")
		export := func(hrid string) (*Export, error) { return FromConsole(w.auto, "application", "", id, hrid) }

		x, err := export("")
		if err != nil {
			w.skip("Application", id, name, err)

			continue
		}

		if x = w.add(id, name, x, export); x != nil {
			w.refs.apps[id] = x.Key
		}
	}
}

func (w *walker) authzEntities() {
	page, err := w.lists.ListAuthzEntities(gamma.ListOpts{All: true}, gamma.AuthzEntityFilter{})
	if err != nil {
		w.listFailed("AuthzEntity", err)

		return
	}

	for _, it := range w.items("AuthzEntity", page) {
		id := str(it, "entityId")

		if src := str(it, "source"); src != "" && src != entitySourceLocal {
			w.skip("AuthzEntity", id, str(it, "entityType"),
				fmt.Errorf("synced from %s: the target creates it from there", src))

			continue
		}

		w.add(id, str(it, "entityType"), authzEntityExport(it, ""), func(hrid string) (*Export, error) {
			return authzEntityExport(it, hrid), nil
		})
	}
}

func (w *walker) authzPolicies() {
	page, err := w.lists.ListAuthzPolicies(gamma.ListOpts{All: true}, "")
	if err != nil {
		w.listFailed("AuthzPolicy", err)

		return
	}

	for _, it := range w.items("AuthzPolicy", page) {
		w.add(str(it, "id"), str(it, "name"), authzPolicyExport(it, ""), func(hrid string) (*Export, error) {
			return authzPolicyExport(it, hrid), nil
		})
	}
}

func (w *walker) catalogServers() {
	page, err := w.lists.ListMCPServers(gamma.ListOpts{All: true})
	if err != nil {
		w.listFailed("CatalogMcpServer", err)

		return
	}

	for _, it := range w.items("CatalogMcpServer", page) {
		w.add(str(it, "id"), str(it, "slug"), catalogServerExport(it, ""), func(hrid string) (*Export, error) {
			return catalogServerExport(it, hrid), nil
		})
	}
}

func (w *walker) apis() {
	items, err := w.mgmtList(w.auto.REST().V2().Lit("apis"), "perPage", v2PageCount)
	if err != nil {
		w.listFailed("ApiV4Definition", err)

		return
	}

	for _, it := range items {
		id, name := str(it, "id"), str(it, "name")

		if v := str(it, "definitionVersion"); v != "" && v != "V4" {
			w.skip("ApiV4Definition", id, name, fmt.Errorf("a %s API: the Automation API declares v4 APIs only", v))

			continue
		}

		var plans map[string]string

		export := func(hrid string) (*Export, error) {
			x, p, err := consoleAPIPlans(w.auto, "api", id, hrid)
			plans = p

			return x, err
		}

		x, err := export("")
		if err != nil {
			w.skip("ApiV4Definition", id, name, err)

			continue
		}

		if x = w.add(id, name, x, export); x != nil {
			w.refs.apis[id] = &apiRef{hrid: x.Key, plans: plans}
			w.apiIDs = append(w.apiIDs, id)
		}
	}
}

// closedSubscription are the statuses a bulk export leaves out.
var closedSubscription = []string{"CLOSED", "REJECTED"}

func (w *walker) subscriptions() {
	for _, apiID := range w.apiIDs {
		items, err := w.mgmtList(w.auto.REST().V2().Lit("apis").ID(apiID).Lit("subscriptions"), "perPage", v2PageCount)
		if err != nil {
			w.skip("Subscription", apiID, "", fmt.Errorf("the subscriptions of this API could not be read: %s",
				clierr.Classify(err).Message))

			continue
		}

		for _, it := range items {
			id := str(it, "id")

			if st := str(it, "status"); contains(closedSubscription, st) {
				w.skip("Subscription", id, "", fmt.Errorf("the subscription is %s", st))

				continue
			}

			export := func(hrid string) (*Export, error) { return subscriptionExport(w.refs, it, hrid) }

			x, err := export("")
			if err != nil {
				w.skip("Subscription", id, "", err)

				continue
			}

			w.add(id, "", x, export)
		}
	}
}

func (w *walker) edge() {
	x, err := ExportObject(w.auto, "EdgeConfiguration", "", singletonKey)
	if err != nil {
		w.skip("EdgeConfiguration", "", "", err)

		return
	}

	w.add("", "", x, nil)
}

// mgmtPageCap stops a management list (100 pages of 100 items).
const mgmtPageCap = 100

// mgmtList reads every page of a management list (v1 applications/_paged
// or a v2 collection): sizeParam names its page size parameter and
// pageCount reads its page count.
func (w *walker) mgmtList(b *client.PathBuilder, sizeParam string, pageCount func([]byte) int) ([]map[string]any, error) {
	var out []map[string]any

	b = b.Query(sizeParam, "100")

	for page := 1; page <= mgmtPageCap; page++ {
		p, err := b.Query("page", itoa(page)).Build()
		if err != nil {
			return nil, err
		}

		raw, err := w.auto.REST().Get(p)
		if err != nil {
			return nil, err
		}

		var env struct {
			Data []json.RawMessage `json:"data"`
		}

		if err := json.Unmarshal(raw, &env); err != nil {
			return nil, clierr.New(clierr.CodeError, "unexpected list answer")
		}

		for _, it := range env.Data {
			out = append(out, decodeObject(it))
		}

		if len(env.Data) == 0 || page >= pageCount(raw) {
			return out, nil
		}
	}

	return out, clierr.New(clierr.CodeError, "the list has more than %d pages", mgmtPageCap)
}

func v1PageCount(raw []byte) int {
	var env struct {
		Page struct {
			TotalPages int `json:"total_pages"`
		} `json:"page"`
	}

	_ = json.Unmarshal(raw, &env)

	return env.Page.TotalPages
}

func v2PageCount(raw []byte) int {
	var env struct {
		Pagination struct {
			PageCount int `json:"pageCount"`
		} `json:"pagination"`
	}

	_ = json.Unmarshal(raw, &env)

	return env.Pagination.PageCount
}

// mdCell makes a value safe for one Markdown table cell.
func mdCell(s string) string {
	s = strings.NewReplacer("|", `\|`, "\n", " ", "\r", " ", "`", "'").Replace(redact.Sanitize(s))
	if s == "" {
		return "-"
	}

	return s
}

// README renders the bundle's README: how to apply it, every object, every
// SECRET_ placeholder, every warning and everything skipped, with why.
func (b *Bundle) README() []byte {
	var r strings.Builder

	ph := b.Placeholders()

	fmt.Fprintf(&r, "# gctl export bundle\n\nWritten by `gctl ai export --all`: %d objects, %d SECRET_ placeholders, %d skipped.\n\n",
		len(b.Items), len(ph), len(b.Skipped))
	r.WriteString("One manifest per object, in one folder per kind; the folder prefix is the apply order.\n\n" +
		"1. Set every SECRET_ variable below (or put a secret:// reference in the manifest instead).\n" +
		"2. `gctl ai diff -f <this directory>`, then `gctl ai apply -f <this directory> --dry-run`.\n\n" +
		"Automation never adopts a console-made object: applying this bundle to the environment it came from " +
		"creates a second copy of each console object. It is meant for another environment.\n\n")

	r.WriteString("## Objects\n\n| Kind | Name | Source id | File |\n|---|---|---|---|\n")

	for _, it := range b.Items {
		name := it.Name
		if name == "" {
			name = it.X.Key
		}

		fmt.Fprintf(&r, "| %s | %s | %s | %s |\n", it.X.Kind, mdCell(name), mdCell(it.ID), mdCell(it.File))
	}

	r.WriteString("\n## Secret placeholders\n\nNames only: no value is exported. A JSON value is the whole object as JSON " +
		"(AuthProfile credentials for a bearer token: `{\"type\":\"bearer\",\"token\":\"<token>\"}`); any other value is the plain string.\n\n" +
		"| Variable | Value | Kind | Object | Field | File |\n|---|---|---|---|---|---|\n")

	for _, p := range ph {
		value := "string"
		if p.JSON {
			value = "JSON object"
		}

		fmt.Fprintf(&r, "| %s | %s | %s | %s | %s | %s |\n", mdCell(p.Env), value, p.Kind, mdCell(p.Key), mdCell(p.Path), mdCell(p.File))
	}

	r.WriteString("\n## Skipped\n\n| Kind | Name | Source id | Reason |\n|---|---|---|---|\n")

	for _, s := range b.Skipped {
		fmt.Fprintf(&r, "| %s | %s | %s | %s |\n", mdCell(s.Kind), mdCell(s.Name), mdCell(s.ID), mdCell(s.Reason))
	}

	r.WriteString("\n## Warnings\n")

	for _, it := range b.Items {
		if len(it.X.Warnings) == 0 {
			continue
		}

		fmt.Fprintf(&r, "\n### %s\n\n", mdCell(it.File))

		for _, wn := range it.X.Warnings {
			fmt.Fprintf(&r, "- %s\n", mdCell(wn))
		}
	}

	return []byte(r.String())
}
