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

package observe_test

import (
	"regexp"
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// wp12 completion r2s5: dashboard create and update compare every field
// with the server's defaults applied (spike WP12-R2S5: a filter without
// "editable" is stored with editable false).

// mutations counts the non-GET requests of the fake.
func mutations(fake *gammafake.Server) int { return len(fake.MutatingRequests()) }

// differs is the "differs" detail of a conflict.
func differs(r leaftest.Result) []string {
	if r.Err == nil {
		return nil
	}

	d, _ := clierr.Classify(r.Err).Details.(map[string]any)
	out, _ := d["differs"].([]string)

	return out
}

// TestDashboardCreateComparesEveryField: a re-run of the same file is
// "exists" (the stored filter carries editable false, the file none); the
// same id and title with another description, widgets or time range is
// exit 6 naming the fields with a hint to update, never "exists"; another
// module is the title/module conflict. None of them sends a POST.
func TestDashboardCreateComparesEveryField(t *testing.T) {
	fake, c := fakeClient(t)
	file := writeFile(t, `{"id":"d-1","title":"t","description":"d1","filters":[{"name":"API","operator":"IN","value":["a"]}],
"widgets":[{"id":"w1","type":"metric-group","items":[]}]}`)

	if r, _ := fakeRun(t, fake, c, "dashboard", "create", "-f", file, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "created" {
		t.Fatalf("create: %v %s", r.Err, r.Stderr)
	}

	if r, _ := fakeRun(t, fake, c, "dashboard", "create", "-f", file, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || mutations(fake) != 1 {
		t.Fatalf("re-run: %v %s, mutations %d", r.Err, r.Stdout, mutations(fake))
	}

	for _, c2 := range []struct{ body, field string }{
		{`{"id":"d-1","title":"t","description":"CHANGED","filters":[{"name":"API","operator":"IN","value":["a"]}],"widgets":[{"id":"w1","type":"metric-group","items":[]}]}`, "description"},
		{`{"id":"d-1","title":"t","description":"d1","filters":[{"name":"API","operator":"IN","value":["a"]}],"widgets":[]}`, "widgets"},
		{`{"id":"d-1","title":"t","description":"d1","filters":[{"name":"API","operator":"IN","value":["a"],"editable":true}],"widgets":[{"id":"w1","type":"metric-group","items":[]}]}`, "filters"},
		{`{"id":"d-1","title":"t","description":"d1","filters":[{"name":"API","operator":"IN","value":["a"]}],"widgets":[{"id":"w1","type":"metric-group","items":[]}],"timeRange":{"type":"relative","period":"7d"}}`, "timeRange"},
	} {
		r, _ := fakeRun(t, fake, c, "dashboard", "create", "-f", writeFile(t, c2.body))
		if r.Code() != 6 || mutations(fake) != 1 || !slices.Equal(differs(r), []string{c2.field}) ||
			!strings.Contains(hintOf(r), "dashboard update d-1 -f") {
			t.Fatalf("other %s: exit %d, differs %v, hint %q, mutations %d", c2.field, r.Code(), differs(r), hintOf(r), mutations(fake))
		}
	}

	r, _ := fakeRun(t, fake, c, "dashboard", "create", "-f", file, "--module", "other")
	if r.Code() != 6 || !slices.Equal(differs(r), []string{"module"}) || mutations(fake) != 1 {
		t.Fatalf("flag module: exit %d, differs %v", r.Code(), differs(r))
	}

	r, _ = fakeRun(t, fake, c, "dashboard", "create", "-f", writeFile(t, `{"id":"d-1","title":"t","module":"esm"}`))
	if r.Code() != 6 || !slices.Contains(differs(r), "module") || !strings.Contains(hintOf(r), "another id") || mutations(fake) != 1 {
		t.Fatalf("other module: exit %d, differs %v, hint %q", r.Code(), differs(r), hintOf(r))
	}
}

// TestDashboardUpdateAppliesTheServerDefaults: a patch whose filters carry
// no "editable" is updated (1 PUT, exit 0, not a read-back conflict) and
// its re-run is "unchanged" with no PUT; an empty description on a
// dashboard without one is unchanged.
func TestDashboardUpdateAppliesTheServerDefaults(t *testing.T) {
	fake, c := fakeClient(t)

	if r, _ := fakeRun(t, fake, c, "dashboard", "create", "-f", writeFile(t, `{"id":"d-2","title":"t"}`)); r.Err != nil {
		t.Fatalf("create: %v", r.Err)
	}

	patch := writeFile(t, `{"filters":[{"name":"API","operator":"IN","value":["b"]}]}`)

	r, _ := fakeRun(t, fake, c, "dashboard", "update", "d-2", "-f", patch, "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "updated" || mutations(fake) != 2 {
		t.Fatalf("update: %v %s, mutations %d", r.Err, r.Stderr, mutations(fake))
	}

	for _, p := range []string{patch, writeFile(t, `{"description":""}`), writeFile(t, `{"description":null,"widgets":[]}`)} {
		r, _ = fakeRun(t, fake, c, "dashboard", "update", "d-2", "-f", p, "-o", "json")
		if r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || mutations(fake) != 2 {
			t.Fatalf("re-run: %v %s, mutations %d", r.Err, r.Stdout, mutations(fake))
		}
	}

	r, _ = fakeRun(t, fake, c, "dashboard", "update", "d-2", "-f", writeFile(t, `{"filters":[{"name":"API","operator":"IN","value":["b"],"editable":true}]}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "updated" || mutations(fake) != 3 {
		t.Fatalf("editable true: %v %s, mutations %d", r.Err, r.Stderr, mutations(fake))
	}
}

// TestDashboardCreateKeysAndModules: a key the server would drop is exit 2
// before any request; a 'dashboard get' output (version, createdAt,
// updatedAt) is accepted and those keys are not sent; a module the server
// rejects is exit 2 before any request, for create and list.
func TestDashboardCreateKeysAndModules(t *testing.T) {
	fake, c := fakeClient(t)

	for _, args := range [][]string{
		{"dashboard", "create", "-f", writeFile(t, `{"id":"d-3","title":"t","widget":[]}`)},
		{"dashboard", "create", "-f", writeFile(t, `{"id":"d-3","title":"t","module":"AIM"}`)},
		{"dashboard", "create", "-f", writeFile(t, `{"id":"d-3","title":"t"}`), "--module", "no_underscore"},
		{"dashboard", "list", "--module", "BOGUS"},
	} {
		if r, n := fakeRun(t, fake, c, args...); r.Code() != 2 || n != 0 {
			t.Fatalf("%v: exit %d, %d requests", args, r.Code(), n)
		}
	}

	got := writeFile(t, `{"id":"d-3","title":"t","module":"aim","version":4,"createdAt":1,"updatedAt":2,"filters":[],"widgets":[]}`)
	if r, _ := fakeRun(t, fake, c, "dashboard", "create", "-f", got, "-o", "json"); r.Err != nil || leaftest.JSON(t, r)["status"] != "created" {
		t.Fatalf("create from a get output: %v %s", r.Err, r.Stderr)
	}

	r, _ := fakeRun(t, fake, c, "dashboard", "get", "d-3", "-o", "json")
	if doc := leaftest.JSON(t, r); doc["version"] != float64(1) || doc["createdAt"] != nil {
		t.Fatalf("the read-only keys were sent: %v", doc)
	}

	r, _ = fakeRun(t, fake, c, "dashboard", "list", "--module", "esm", "-o", "json")
	if data, _ := leaftest.JSON(t, r)["data"].([]any); r.Err != nil || len(data) != 0 {
		t.Fatalf("list of another module: %v %v", r.Err, data)
	}
}

// TestFilterResolveAgainstTheFake: the table has one row per id sent (LABEL
// "-" when the server left it out) and a stderr warning counts them; JSON is
// the server's answer; a body the server would refuse (another key,
// "values", no ids) is exit 2 with no request.
func TestFilterResolveAgainstTheFake(t *testing.T) {
	fake, c := fakeClient(t)
	body := writeFile(t, `{"entries":[{"filterName":"API","ids":["api-1","api-x"]},{"filterName":"NOPE","ids":["a"]}]}`)

	r, n := fakeRun(t, fake, c, "filter", "resolve", "-f", body)
	if r.Err != nil || n != 1 || !strings.Contains(r.Stdout, "FILTER") || !regexp.MustCompile(`(?m)^API\s+api-x\s+-$`).MatchString(r.Stdout) ||
		!strings.Contains(r.Stdout, "placeholder-api") || !strings.Contains(r.Stdout, "NOPE") ||
		!strings.Contains(r.Stderr, "2 of 3 ids have no label") {
		t.Fatalf("table: %v, %d requests\n%s\n%s", r.Err, n, r.Stdout, r.Stderr)
	}

	r, _ = fakeRun(t, fake, c, "filter", "resolve", "-f", body, "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || jsonText(doc["entries"]) !=
		`[{"filterName":"API","labels":{"api-1":"placeholder-api"}},{"filterName":"NOPE","labels":{}}]` {
		t.Fatalf("json: %v %v", r.Err, doc)
	}

	r, _ = fakeRun(t, fake, c, "filter", "resolve", "-f", writeFile(t, `{"entries":[{"filterName":"API","ids":["api-1"]}]}`))
	if r.Err != nil || strings.Contains(r.Stderr, "Warning") {
		t.Fatalf("all resolved: %v, stderr %q", r.Err, r.Stderr)
	}

	for _, bad := range []string{
		`{"entries":[]}`, `{}`, `{"entries":[{"filterName":"API","ids":["a"]}],"extra":1}`,
		`{"entries":[{"filterName":"API","values":["a"]}]}`, `{"entries":[{"filterName":"API","ids":[]}]}`,
		`{"entries":[{"ids":["a"]}]}`, `{"entries":["API"]}`, `{"entries":[{"filterName":"API","ids":[1]}]}`,
	} {
		if r, n := fakeRun(t, fake, c, "filter", "resolve", "-f", writeFile(t, bad)); r.Code() != 2 || n != 0 {
			t.Errorf("%s: exit %d, %d requests", bad, r.Code(), n)
		}
	}
}

// TestLogMessagesOfAnUnknownRequest: the server answers the messages of any
// request id with an empty list; an empty answer reads the log itself and an
// unknown request is exit 5 with a hint (2 GETs); a known request without
// messages stays exit 0.
func TestLogMessagesOfAnUnknownRequest(t *testing.T) {
	fake, c := fakeClient(t)

	r, n := fakeRun(t, fake, c, "log", "messages", "req-nope", "--api", "api-1", "-o", "json")
	if r.Code() != 5 || n != 2 || !strings.Contains(hintOf(r), "observe logs --api api-1") {
		t.Fatalf("unknown request: exit %d, %d requests, hint %q", r.Code(), n, hintOf(r))
	}

	r, n = fakeRun(t, fake, c, "log", "messages", "req-1", "--api", "api-1", "-o", "json")
	if r.Err != nil || n != 2 || leaftest.JSON(t, r)["data"] == nil {
		t.Fatalf("known request without messages: %v, %d requests", r.Err, n)
	}
}
