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

package catalog

import (
	"encoding/json"
	"fmt"
	"net/http"
	"reflect"
	"sort"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/agent/leafkit"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/redact"
)

// entity is one catalog object type with CRUD routes.
type entity struct {
	kind     string // plan kind and output field
	label    string // human noun
	path     string // plan path of the collection
	cli      string // command group ("catalog model"), for examples and hints
	get      func(svc gamma.Service, id string) ([]byte, error)
	create   func(svc gamma.Service, body any) ([]byte, error)
	prepare  func(svc gamma.Service, id string, patch []byte) (*gamma.PreparedWrite, error)
	remove   func(svc gamma.Service, id string) error
	fields   func(m map[string]any) map[string]any
	updFlds  []string
	delNotes func(svc gamma.Service, m map[string]any) []string
	// delGuard, when set, refuses a delete before any write (exit 6); m is
	// the object the plan read.
	delGuard func(svc gamma.Service, id string, m map[string]any) error
	// key, when set, is the definition field the server keeps unique: create
	// looks it up first (WP5-R4).
	key *createKey
	// escalate, when set, makes update a W → D leaf (07 T7): it lists why a
	// patch is dangerous for the current (redacted) object.
	escalate func(before, patch map[string]any) []string
	// updGuard, when set, refuses an update that changes something before
	// any write (also on --dry-run); merged is the redacted request the PUT
	// would send.
	updGuard func(svc gamma.Service, id string, before, merged map[string]any) error
	// updLong is appended to the update leaf's help.
	updLong string
}

// envelopeFields reports a catalog envelope (model, knowledge, item).
func envelopeFields(m map[string]any) map[string]any {
	out := leafkit.Pick(m, "kind", "entityId", "slug", "sourceId", "sourceKind")
	if n := displayName(m); n != "" {
		out["name"] = n
	}

	return out
}

// createKey is the definition field the server keeps unique for a create,
// in any case (WP5-R4: a knowledge entry's name, environment-wide — 409
// knowledge.already-exists; WP5-R13: a model's queryName, per slug — see
// modelKeyClash), and the list that finds its holders (q matches it,
// ignoring case).
type createKey struct {
	field string
	// scope says where the key is unique, for the help and the errors.
	scope string
	list  func(svc gamma.Service, q string) (gamma.Page, error)
	// clash, when set, reports whether a holder of the key (same value in
	// any case) blocks the request; nil: every holder does.
	clash func(svc gamma.Service, req, holder map[string]any) (bool, error)
}

// blocks reports whether the listed object holds the key value want (any
// case) in a way that blocks the request.
func (k *createKey) blocks(svc gamma.Service, req, listed map[string]any, want string) (bool, error) {
	if !strings.EqualFold(leafkit.Str(listed, "definition."+k.field), want) {
		return false, nil // q matches a substring
	}

	if k.clash == nil {
		return true, nil
	}

	return k.clash(svc, req, listed)
}

// existing looks the create's key up before anything is sent. The holder
// of the key that matches the request (same sourceId, every requested
// definition field equal) is reported "exists"; any other holder exits 6
// with nothing sent. No holder: nil.
func (e entity) existing(svc gamma.Service, body json.RawMessage) (*aicmd.Action, error) {
	if e.key == nil {
		return nil, nil
	}

	req := leafkit.Decode(body)

	want := leafkit.Str(req, "definition."+e.key.field)
	if want == "" {
		return nil, nil // nothing to collide with (a model without queryName)
	}

	pg, err := e.key.list(svc, want)
	if err != nil {
		return nil, err
	}

	for _, raw := range pg.Items {
		listed := leafkit.Decode(raw)
		if hit, err := e.key.blocks(svc, req, listed, want); err != nil || !hit {
			if err != nil {
				return nil, err
			}

			continue
		}

		id := leafkit.Str(listed, "id")

		stored, err := e.get(svc, id)
		if err != nil {
			return nil, err
		}

		cur := leafkit.Decode(stored)
		if sameRequest(req, cur) {
			return &aicmd.Action{ID: id, Status: "exists", Fields: e.fields(cur)}, nil
		}

		return nil, clierr.Conflict("%s %s %s already uses %s %q (the server keeps it unique %s); nothing was sent",
			e.label, id, clierr.Sanitize(leafkit.Str(cur, "definition.name")), e.key.field, clierr.Sanitize(want), e.key.scope).
			WithDetails(map[string]any{"id": id, e.key.field: leafkit.Str(cur, "definition."+e.key.field)}).
			WithHint("change it with 'gctl ai " + e.cli + " update " + hintID(id, "<id from error.details>") + " -f <patch>', or pick another " + e.key.field)
	}

	if pg.Truncated {
		return nil, clierr.Conflict("too many %ss match %s %q to prove it is free; nothing was sent", e.label, e.key.field, clierr.Sanitize(want))
	}

	return nil, nil
}

// sameRequest reports whether the stored object already is what the create
// asks for: every top-level request field but definition equal, and every
// requested definition field equal (the server adds its own, e.g. origin).
func sameRequest(req, stored map[string]any) bool {
	for k, v := range req {
		if k == "definition" {
			continue
		}

		if !reflect.DeepEqual(v, stored[k]) {
			return false
		}
	}

	want, _ := req["definition"].(map[string]any)
	have, _ := stored["definition"].(map[string]any)

	for k, v := range want {
		if !reflect.DeepEqual(v, have[k]) {
			return false
		}
	}

	return true
}

// createLeaf builds `<entity> create`: the body comes from -f, or from
// build() when the entity has flag shortcuts. An entity with a key looks it
// up first (existing). The read-back GETs the new id.
func (e entity) createLeaf(f *factory.Factory, s leafkit.Spec, flags func(cmd *cobra.Command), build func() (json.RawMessage, error)) *cobra.Command {
	var file string

	if e.key != nil {
		s.Idempotent = leafkit.True
		s.Long += " The server keeps definition." + e.key.field + " unique " + e.key.scope + ": gctl " +
			"looks it up first. When a " + e.label + " with that " + e.key.field + " already matches the request " +
			"(same sourceId, every given definition field equal) nothing is sent and the status is \"exists\"; " +
			"any other holder of it exits 6 with nothing sent."
	}

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Request document (JSON or YAML; - for stdin)")

		if flags != nil {
			flags(cmd)
		}
	}, func(svc gamma.Service, _ []string) (*leafkit.Planned, error) {
		body, err := createBody(f, s.Use, file, build)
		if err != nil {
			return nil, err
		}

		found, err := e.existing(svc, body)
		if err != nil {
			return nil, err
		}

		if found != nil {
			return &leafkit.Planned{Unchanged: found}, nil
		}

		return &leafkit.Planned{
			Steps: []leafkit.Step{{
				Item: leafkit.WithBody(leafkit.Item("create", http.MethodPost, e.path, e.kind, "", ""), body),
				Run:  func() ([]byte, error) { return e.create(svc, body) },
			}},
			Result: func(resp [][]byte) (aicmd.Action, error) {
				id := leafkit.Str(leafkit.Decode(resp[0]), "id")
				if id == "" {
					return aicmd.Action{}, clierr.New(clierr.CodeError, "the server answered no %s id", e.label)
				}

				raw, err := e.get(svc, id)
				if err != nil {
					return aicmd.Action{}, err
				}

				return aicmd.Action{ID: id, Status: "created", Fields: e.fields(leafkit.Decode(raw))}, nil
			},
		}, nil
	})
}

// createBody reads -f, or builds the body from the shortcut flags; one of
// the two is required.
func createBody(f *factory.Factory, use, file string, build func() (json.RawMessage, error)) (json.RawMessage, error) {
	var shortcut json.RawMessage

	if build != nil {
		var err error
		if shortcut, err = build(); err != nil {
			return nil, err
		}
	}

	switch {
	case file != "" && shortcut != nil:
		return nil, clierr.Usage("-f cannot be combined with the field flags")
	case file != "":
		return leafkit.ReadDoc(file, f.IOStreams.In, "-f")
	case shortcut != nil:
		return shortcut, nil
	default:
		return nil, clierr.Usage("-f is required").WithHint("run '" + use + " --help' for the document shape")
	}
}

// updateLeaf builds `<entity> update <id> -f`: a merge patch on the
// current request fields; nothing is sent when nothing changes.
func (e entity) updateLeaf(f *factory.Factory) *cobra.Command {
	var file string

	s := spec("update", "Update a "+e.label+" from a merge-patch document", []string{"id"}, cmdmeta.TierWrite)
	s.Idempotent = leafkit.True
	s.Long = "Merge the -f document (RFC 7386 JSON merge patch) into the " + e.label + "'s current request fields " +
		"and send the result (the server replaces the whole object). A patch that changes nothing sends nothing; " +
		"a patch that sets a secret field is always sent. Updatable fields: " + strings.Join(e.updFlds, ", ") + ". " +
		"The read-back must hold every field the patch sets (secret fields are not compared): otherwise the update " +
		"exits 6 after the write." + e.updLong

	if e.cli != "" {
		s.Example = "gctl ai " + e.cli + " update <id> -f patch.yaml --dry-run -o json"
	}

	if e.escalate != nil {
		s.MaxTier = cmdmeta.TierDangerous
		s.SecurityRelevant = true
	}

	return leafkit.Mutate(f, s, func(cmd *cobra.Command) {
		cmd.Flags().StringVarP(&file, "file", "f", "", "Merge-patch document (JSON or YAML; - for stdin)")
	}, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		patch, err := leafkit.ReadDoc(file, f.IOStreams.In, "-f")
		if err != nil {
			return nil, err
		}

		pw, err := e.prepare(svc, id, patch)
		if err != nil {
			return nil, err
		}

		if !pw.Changed {
			return &leafkit.Planned{Unchanged: &aicmd.Action{ID: id, Status: "unchanged", Fields: e.fields(leafkit.Decode(pw.Before))}}, nil
		}

		if e.updGuard != nil {
			if err := e.updGuard(svc, id, leafkit.Decode(pw.Before), leafkit.Decode(pw.RedactedBody())); err != nil {
				return nil, err
			}
		}

		item := leafkit.WithBefore(leafkit.Item("update", http.MethodPut, e.path+"/{id}", e.kind, id, "send the merged request fields"), pw.Before)
		item.BodyDigest = aicmd.BodyDigest(pw.RedactedBody())

		var dangerous []string
		if e.escalate != nil {
			dangerous = e.escalate(leafkit.Decode(pw.Before), leafkit.Decode(patch))
		}

		return &leafkit.Planned{
			Dangerous: dangerous,
			Steps:     []leafkit.Step{{Item: item, Run: func() ([]byte, error) { return svc.CommitWrite(pw) }}},
			Result:    func([][]byte) (aicmd.Action, error) { return e.updated(svc, id, patch) },
		}, nil
	})
}

// updated is the update's read-back: the stored object must hold the patch
// (readBackDiffers), else exit 6 after the write.
func (e entity) updated(svc gamma.Service, id string, patch []byte) (aicmd.Action, error) {
	raw, err := e.get(svc, id)
	if err != nil {
		return aicmd.Action{}, err
	}

	stored := leafkit.Decode(raw)
	if differs := readBackDiffers(leafkit.Decode(patch), stored); len(differs) > 0 {
		return aicmd.Action{}, clierr.Conflict("the %s was updated but reads back other values for %s (05 §4.2)", e.label, strings.Join(differs, ", ")).
			WithDetails(map[string]any{"id": id, "differs": differs}).
			WithHint("run 'gctl ai " + e.cli + " get " + hintID(id, "<id>") + " -o json' to see what the server stored")
	}

	return aicmd.Action{ID: id, Status: "updated", Fields: e.fields(stored)}, nil
}

// readBackDiffers lists the patch paths the read-back does not hold (05
// §4.2: a W leaf reports the observed state, and a state other than the
// intended one is exit 6). A null in the patch must read back absent; a
// secret-named key is not compared (the server masks or omits it, and a
// comparison would be an equality oracle); a value the server stores masked
// counts as applied; numbers compare by value; a JSON object string (an
// agent-provider configuration) compares decoded. Paths only, never values.
func readBackDiffers(patch, stored map[string]any) []string {
	var out []string

	patchDiffers(patch, stored, "", &out)
	sort.Strings(out)

	return out
}

func patchDiffers(want, have map[string]any, prefix string, out *[]string) {
	for k, v := range want {
		if redact.IsSecretKey(k) {
			continue
		}

		path := prefix + k
		if !valueApplied(v, have[k], path, out) {
			*out = append(*out, clierr.Sanitize(path))
		}
	}
}

// valueApplied reports whether have holds the patch value want; nested
// differences are added to out by patchDiffers (and then count as held).
func valueApplied(want, have any, path string, out *[]string) bool {
	if h, ok := have.(string); ok && h == redact.Mask {
		return true
	}

	switch w := want.(type) {
	case nil:
		return have == nil
	case map[string]any:
		h, ok := have.(map[string]any)
		if !ok {
			return len(w) == 0 && have == nil
		}

		patchDiffers(w, h, path+".", out)

		return true
	case json.Number:
		h, ok := have.(json.Number)

		return ok && sameNumber(w, h)
	case string:
		h, _ := have.(string)

		if w != h && strings.HasPrefix(strings.TrimSpace(w), "{") && strings.HasPrefix(strings.TrimSpace(h), "{") {
			wd, hd := leafkit.Decode([]byte(w)), leafkit.Decode([]byte(h))
			if len(wd) > 0 {
				patchDiffers(wd, hd, path+".", out)

				return true
			}
		}

		return w == h
	default:
		var masked []string

		return coversMasked(want, have, path, &masked)
	}
}

func sameNumber(a, b json.Number) bool {
	if a == b {
		return true
	}

	x, errA := a.Float64()
	y, errB := b.Float64()

	return errA == nil && errB == nil && x == y
}

// deleteLeaf builds `<entity> delete <id>` (dangerous): the plan reads the
// object (exit 5 when absent), the read-back requires a 404.
func (e entity) deleteLeaf(f *factory.Factory, long string) *cobra.Command {
	s := spec("delete", "Delete a "+e.label, []string{"id"}, cmdmeta.TierDangerous)
	s.Long = long

	if e.cli != "" {
		s.Example = "gctl ai " + e.cli + " delete <id> --dry-run -o json\n" +
			"gctl ai " + e.cli + " delete <id> --confirm <token> -o json"
	}

	return leafkit.Mutate(f, s, nil, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		id := args[0]

		raw, err := e.get(svc, id)
		if err != nil {
			return nil, err
		}

		m := leafkit.Decode(raw)

		if e.delGuard != nil {
			if err := e.delGuard(svc, id, m); err != nil {
				return nil, err
			}
		}
		notes := []string{fmt.Sprintf("deletes %s %q", e.label, firstNonEmpty(displayName(m), leafkit.Str(m, "slug"), id))}

		if e.delNotes != nil {
			notes = append(notes, e.delNotes(svc, m)...)
		}

		return &leafkit.Planned{
			Notes: notes,
			Steps: []leafkit.Step{{
				Item: leafkit.WithBefore(leafkit.Item("delete", http.MethodDelete, e.path+"/{id}", e.kind, id, ""), raw),
				Run:  func() ([]byte, error) { return nil, inUseError(e.remove(svc, id)) },
			}},
			Result: func([][]byte) (aicmd.Action, error) {
				return leafkit.ConfirmGone(e.kind, id, func() ([]byte, error) { return e.get(svc, id) })
			},
		}, nil
	})
}

// inUseError adds the way out to a server refusal of a delete because
// another object uses the target (WP5-R12: 409 model.in_use, source.in_use;
// the server message names the users, details carry them). Nothing was
// deleted, and the same delete fails again until the reference is gone.
func inUseError(err error) error {
	if err == nil {
		return nil
	}

	ce := clierr.Classify(err)
	if !strings.HasSuffix(ce.TechnicalCode, ".in_use") {
		return err
	}

	switch ce.TechnicalCode { // a 409 is already not retryable
	case "model.in_use":
		return ce.WithHint("nothing was deleted: the LLM proxies named in serverMessage use this model; remove it from their " +
			"providers ('gctl ai llm-proxy set <apiId> --section providers -f <body>') or delete those proxies, then retry")
	case "source.in_use":
		return ce.WithHint("nothing was deleted: the LLM proxies or MCP Studios named in serverMessage use this source or " +
			"its items; remove those references (or delete them), then retry")
	default:
		return ce.WithHint("nothing was deleted: the objects named in serverMessage use it; remove those references, then retry")
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}

	return ""
}

// outbound builds a write leaf whose answer is the server's response: an
// outbound or job-starting call that stores nothing of its own (07 T8).
func outbound(f *factory.Factory, s leafkit.Spec, flags func(cmd *cobra.Command), note string,
	plan func(svc gamma.Service, args []string) (leafkit.Step, error),
) *cobra.Command {
	return leafkit.Mutate(f, s, flags, func(svc gamma.Service, args []string) (*leafkit.Planned, error) {
		step, err := plan(svc, args)
		if err != nil {
			return nil, err
		}

		var notes []string
		if note != "" {
			notes = append(notes, note)
		}

		return &leafkit.Planned{
			Notes:  notes,
			Steps:  []leafkit.Step{step},
			Output: func(resp [][]byte) error { return leafkit.PrintDoc(f, resp[0], "") },
		}, nil
	})
}

// fileBody reads -f for an outbound leaf.
func fileBody(f *factory.Factory, file string) (json.RawMessage, error) {
	return leafkit.ReadDoc(file, f.IOStreams.In, "-f")
}

// splitIDs flattens repeated or comma-separated id flags and refuses empty.
func splitIDs(flag string, values []string) ([]string, error) {
	var out []string

	for _, v := range values {
		for _, p := range strings.Split(v, ",") {
			if p = strings.TrimSpace(p); p != "" {
				out = append(out, p)
			}
		}
	}

	if len(out) == 0 {
		return nil, clierr.Usage("--%s is required (repeatable)", flag)
	}

	return out, nil
}

// hintID returns a server-supplied id for a suggested command line only when
// it is safe to paste raw (client.ValidatePrintableID: no quotes, spaces or
// shell characters), else the placeholder (SEC-10: hint text never carries a
// server string; the same rule as authz hintID and mcpcli.HintID).
func hintID(id, placeholder string) string {
	if client.ValidatePrintableID(id) == nil {
		return id
	}

	return placeholder
}
