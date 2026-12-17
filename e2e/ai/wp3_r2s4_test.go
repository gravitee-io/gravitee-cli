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

//go:build e2e_gamma

package aie2e

import (
	"encoding/json"
	"net/url"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil/mcpfake"
)

// Completion r2s4 (spike WP3-R2S4-1, PG-WP3-15): mcp-studio create with
// every option, live: its refusals before any write, the read-back of
// prompts, resources, filter and upstream credential, the rerun, compose's
// name check and that compose keeps prompts and resources.

// m11Server imports one in-test upstream and returns its id and the ids of
// its tools, prompts and resources (in list order).
func m11Server(t *testing.T, name string, opts mcpfake.Options) (string, map[string][]string) {
	t.Helper()

	up := mcpfake.New(opts)
	t.Cleanup(up.Close)

	srv := wp3OK(t, "M3b.11", "mcp-server", "import", "--url", up.URL+"/mcp", "--discover-locally", "--name", name)
	sid := wp3Str(srv, "id")

	if sid == "" || wp3Str(srv, "name") != name {
		t.Fatal("import: no id or not this run's name")
	}

	proxy.Register(sid)

	done := false
	wp3Cleanup(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid), &done)

	ids := map[string][]string{}

	for _, kind := range []string{"tools", "prompts", "resources"} {
		data, _ := wp3OK(t, "M3b.11", "mcp-server", kind, sid, "--all")["data"].([]any)
		for _, d := range data {
			m, _ := d.(map[string]any)
			ids[kind] = append(ids[kind], wp3Str(m, "id"))
		}
	}

	return sid, ids
}

// m11Served counts what a studio's endpoints serve, read raw.
func m11Served(t *testing.T, id string) map[string]int {
	t.Helper()

	_, b := rawGet(t, gammaBase+"/modules/aim/mcp-proxies/"+url.PathEscape(id))

	var st struct {
		FilterToolsList bool `json:"filterToolsList"`
		EndpointGroups  []struct {
			Endpoints []struct {
				Configuration struct {
					Specification map[string][]any `json:"specification"`
				} `json:"configuration"`
			} `json:"endpoints"`
		} `json:"endpointGroups"`
	}

	_ = json.Unmarshal(b, &st)
	out := map[string]int{}

	if st.FilterToolsList {
		out["filter"] = 1
	}

	for _, g := range st.EndpointGroups {
		for _, e := range g.Endpoints {
			for k, v := range e.Configuration.Specification {
				out[k] += len(v)
			}
		}
	}

	return out
}

// TestM3b11_StudioCreateWithEveryOption is the live proof of the r2s4
// create and compose checks.
func TestM3b11_StudioCreateWithEveryOption(t *testing.T) {
	requireWrite(t)

	p := runPrefix()
	aim := gammaBase + "/modules/aim"

	// A: tool1, tool2, one prompt, one resource. B: tool1 (A's tool1 name).
	sa, a := m11Server(t, p+"m11a", mcpfake.Options{Name: p + "m11a", Tools: 2, Prompts: 1, Resources: 1})
	sb, b := m11Server(t, p+"m11b", mcpfake.Options{Name: p + "m11b", Tools: 1})

	if len(a["tools"]) != 2 || len(a["prompts"]) != 1 || len(a["resources"]) != 1 || len(b["tools"]) != 1 {
		t.Fatalf("upstream children: %d/%d/%d, %d", len(a["tools"]), len(a["prompts"]), len(a["resources"]), len(b["tools"]))
	}

	names, _ := wp3ToolNames(t, "M3b.11", sa)
	tool1 := names["tool1"]
	tool2 := names["tool2"]
	bNames, _ := wp3ToolNames(t, "M3b.11", sb)
	bTool1 := bNames["tool1"]

	if tool1 == "" || tool2 == "" || bTool1 == "" {
		t.Fatal("the upstream tools are not named tool1/tool2")
	}

	name := p + "m11st"
	base := []string{"mcp-studio", "create", "--name", name, "--context-path", "/" + name}
	bearer := wp3File(t, "b.json", map[string]any{"type": "bearer", "token": wp3Synthetic("m11")})

	m11Refusals(t, base, sa, sb, a, tool1, tool2, bTool1)

	create := append(append([]string{}, base...), "--tool", tool1, "--prompt", a["prompts"][0], "--resource", a["resources"][0],
		"--fga", "--filter-tools-list", "--description", "dr-e2e studio", "--upstream-auth-file", bearer, "--upstream-auth-server", sa)

	st := wp3OK(t, "M3b.11", create...)
	id := wp3Str(st, "id")

	if id == "" || st["status"] != "created" || st["tools"] != float64(1) {
		t.Fatalf("create: %v", st["status"])
	}

	deleted := false
	wp3Cleanup(t, aim+"/mcp-proxies/"+url.PathEscape(id), &deleted)

	if got := m11Served(t, id); got["tools"] != 1 || got["prompts"] != 1 || got["resources"] != 1 || got["filter"] != 1 {
		t.Fatalf("raw read-back: %v", got)
	}

	if auths := m3b8RawAuths(t, id); auths[tool1]["type"] != "bearer" {
		t.Fatalf("raw upstream auth: %v", auths[tool1]["type"])
	}

	// Rerun: the path is taken, exit 6, nothing written.
	wp3Refused(t, "M3b.11", 6, create...)

	m11Compose(t, id, tool1, tool2, bTool1)

	r := wp3Run(t, "M3b.11", "mcp-proxy", "get", id)
	if r.Code != 0 || strings.Contains(r.Stdout, "dr-e2e-synthetic-") {
		t.Fatalf("get: exit %d or the credential is not masked", r.Code)
	}

	wp3Confirm(t, "M3b.11", "mcp-proxy", "delete", id)
	deleted = true

	wp3Gone(t, aim+"/mcp-proxies/"+url.PathEscape(id))

	for _, sid := range []string{sa, sb} {
		wp3Confirm(t, "M3b.11", "mcp-server", "delete", sid)
		wp3Gone(t, aim+"/catalog/mcp-servers/"+url.PathEscape(sid))
	}
}

// m3b5ChildRename (r2s3 follow-up): per kind, live, an update that renames
// a prompt to a sibling's name, or a resource to a sibling's uri, is exit 6
// and a blank one exit 2, both before any write (AIM would store two
// children with one name, PG-WP3-13).
func m3b5ChildRename(t *testing.T, sid, kind, cid string, def map[string]any) {
	t.Helper()

	key := "name"
	if kind == "resource" {
		key = "uri"
	}

	sibling := map[string]any{}
	for k, v := range def {
		sibling[k] = v
	}

	v, _ := def[key].(string)
	sibling[key] = v + "-2"

	if kind == "resource" {
		sibling["name"] = v + "-2"
	}

	out := wp3OK(t, "M3b.5", "mcp-server", kind, "add", sid, "-f", wp3File(t, kind+"-sib.json", sibling))
	sib := wp3Str(out, "id")

	if sib == "" || out["status"] != "created" {
		t.Fatalf("%s sibling add: %v", kind, out["status"])
	}

	wp3Refused(t, "M3b.5", 6, "mcp-server", kind, "update", sid, cid, "-f", wp3File(t, kind+"-ren.json", map[string]any{key: sibling[key]}))
	wp3Refused(t, "M3b.5", 2, "mcp-server", kind, "update", sid, cid, "-f", wp3File(t, kind+"-blank.json", map[string]any{key: ""}))

	wp3Confirm(t, "M3b.5", "mcp-server", kind, "delete", sid, sib)
	wp3Gone(t, gammaBase+"/modules/aim/catalog/mcp-servers/"+url.PathEscape(sid)+"/"+kind+"s/"+url.PathEscape(sib))
}

// m11Refusals: exit 2 and nothing persisted (AIM would drop an unknown
// prompt or resource silently, PG-WP3-15; it answers 400 to the rest).
func m11Refusals(t *testing.T, base []string, sa, sb string, a map[string][]string, tool1, tool2, bTool1 string) {
	t.Helper()

	bearer := wp3File(t, "rb.json", map[string]any{"type": "bearer", "token": wp3Synthetic("m11r")})
	noToken := wp3File(t, "nt.json", map[string]any{"type": "bearer"})

	for _, extra := range [][]string{
		{"--tool", tool1, "--prompt", wp3MissingID},
		{"--tool", tool1, "--resource", wp3MissingID},
		{"--tool", tool1, "--prompt", tool2},
		{"--tool", tool1, "--resource", a["prompts"][0]},
		{"--tool", tool1, "--filter-tools-list"},
		{"--tool", tool1, "--upstream-auth-file", noToken, "--upstream-auth-server", sa},
		{"--tool", tool1, "--upstream-auth-file", bearer, "--upstream-auth-server", sb},
		{"--tool", tool1, "--tool", bTool1},
	} {
		wp3Refused(t, "M3b.11", 2, append(append([]string{}, base...), extra...)...)
	}
}

// m11Compose: B's tool1 next to A's tool1 is exit 2; A's tool2 is added
// (FGA on: W), the prompt and the resource stay; the same set again writes
// nothing.
func m11Compose(t *testing.T, id, tool1, tool2, bTool1 string) {
	t.Helper()

	wp3Refused(t, "M3b.11", 2, "mcp-studio", "compose", id, "--add", bTool1)

	if out := wp3OK(t, "M3b.11", "mcp-studio", "compose", id, "--add", tool2); out["tools"] != float64(2) {
		t.Fatalf("compose --add: %v tools", out["tools"])
	}

	if got := m11Served(t, id); got["tools"] != 2 || got["prompts"] != 1 || got["resources"] != 1 {
		t.Fatalf("raw after compose: %v", got)
	}

	wp3Idempotent(t, "M3b.11", "mcp-studio", "compose", id, "--tool", tool1, "--tool", tool2)
}
