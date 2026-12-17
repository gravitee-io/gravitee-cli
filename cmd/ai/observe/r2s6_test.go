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
	"net/http"
	"slices"
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/observe/leaf/leaftest"
	"gravitee.io/gctl/internal/testutil/gammafake"
)

// wp12 completion r2s6: metric writes compare the stored state (spike
// WP12-R2S6: no label, exposed true and no unit when left out; a blank
// label and an empty unit are not stored; other JSON types are coerced),
// the unknown type prefix is refused before any call, metric list keeps
// refreshedAt, and trace filters is honest about paging and names.

// puts counts the PUTs the fake received.
func puts(fake *gammafake.Server) int {
	n := 0

	for _, r := range fake.MutatingRequests() {
		if r.Method == http.MethodPut {
			n++
		}
	}

	return n
}

// TestMetricDeclareComparesTheServerDefaults: a re-run with a file that
// leaves out exposed (stored false) or the label (stored) is exit 6 naming
// the field, not "exists"; a file that spells the defaults (blank label,
// null exposed, empty unit) is "exists". None of them sends a POST.
func TestMetricDeclareComparesTheServerDefaults(t *testing.T) {
	fake, c := fakeClient(t)

	if r, _ := fakeRun(t, fake, c, "metric", "declare", "-f", writeFile(t, `{"name":"custom.r6","label":"L","exposed":false}`)); r.Err != nil {
		t.Fatalf("declare: %v", r.Err)
	}

	for _, c2 := range []struct{ body, field string }{
		{`{"name":"custom.r6","label":"L"}`, "exposed"},
		{`{"name":"custom.r6","exposed":false}`, "label"},
		{`{"name":"custom.r6","label":"other","exposed":false}`, "label"},
	} {
		r, _ := fakeRun(t, fake, c, "metric", "declare", "-f", writeFile(t, c2.body))
		if r.Code() != 6 || !slices.Equal(differs(r), []string{c2.field}) || !strings.Contains(hintOf(r), "metric update custom.r6 -f") || mutations(fake) != 1 {
			t.Fatalf("%s: exit %d, differs %v, hint %q, mutations %d", c2.body, r.Code(), differs(r), hintOf(r), mutations(fake))
		}
	}

	if r, _ := fakeRun(t, fake, c, "metric", "declare", "-f", writeFile(t, `{"name":"custom.r6b"}`)); r.Err != nil || mutations(fake) != 2 {
		t.Fatalf("declare bare: %v", r.Err)
	}

	for _, body := range []string{
		`{"name":"custom.r6","label":"L","exposed":false,"unit":""}`,
		`{"name":"custom.r6b","label":"  ","exposed":null,"unit":null}`,
		`{"name":"custom.r6b","exposed":true}`,
	} {
		r, _ := fakeRun(t, fake, c, "metric", "declare", "-f", writeFile(t, body), "-o", "json")
		if r.Err != nil || leaftest.JSON(t, r)["status"] != "exists" || mutations(fake) != 2 {
			t.Fatalf("%s: %v %s, mutations %d", body, r.Err, r.Stdout, mutations(fake))
		}
	}
}

// TestMetricWritesRefuseOtherTypes: a label or unit that is not a string
// and an exposed that is not a boolean are exit 2 with no request (the
// server would coerce them and the read-back would not match the file).
func TestMetricWritesRefuseOtherTypes(t *testing.T) {
	fake, c := fakeClient(t)

	for _, args := range [][]string{
		{"declare", "-f", writeFile(t, `{"name":"custom.r6","label":5}`)},
		{"declare", "-f", writeFile(t, `{"name":"custom.r6","exposed":"false"}`)},
		{"declare", "-f", writeFile(t, `{"name":"additional-metrics.long_r6","unit":1}`)},
		{"update", "custom.actor", "-f", writeFile(t, `{"exposed":"false"}`)},
		{"update", "custom.actor", "-f", writeFile(t, `{"label":["x"]}`)},
	} {
		if r, n := fakeRun(t, fake, c, append([]string{"metric"}, args...)...); r.Code() != 2 || n != 0 {
			t.Errorf("%v: exit %d, %d requests, want 2 and 0", args, r.Code(), n)
		}
	}
}

// TestMetricUpdateClearsAField: a blank label and a null unit clear the
// field (1 PUT each, the read-back agrees); their re-runs are unchanged
// with no PUT; an empty unit on a custom metric is no unit (unchanged, not
// refused).
func TestMetricUpdateClearsAField(t *testing.T) {
	fake, c := fakeClient(t)
	name := "additional-metrics.long_r6"

	if r, _ := fakeRun(t, fake, c, "metric", "declare", "-f", writeFile(t, `{"name":"`+name+`","label":"L","unit":"COUNT","exposed":false}`)); r.Err != nil {
		t.Fatalf("declare: %v", r.Err)
	}

	steps := []struct {
		patch, status string
		puts          int
	}{
		{`{"label":""}`, "updated", 1},
		{`{"label":""}`, "unchanged", 1},
		{`{"label":null}`, "unchanged", 1},
		{`{"unit":null}`, "updated", 2},
		{`{"unit":""}`, "unchanged", 2},
	}

	for _, s := range steps {
		r, _ := fakeRun(t, fake, c, "metric", "update", name, "-f", writeFile(t, s.patch), "-o", "json")
		if doc := leaftest.JSON(t, r); r.Err != nil || doc["status"] != s.status || puts(fake) != s.puts {
			t.Fatalf("%s: %v %s, PUTs %d", s.patch, r.Err, r.Stdout, puts(fake))
		}
	}

	r, _ := fakeRun(t, fake, c, "metric", "get", name, "-o", "json")
	if doc := leaftest.JSON(t, r); doc["label"] != nil || doc["unit"] != nil || doc["exposed"] != false {
		t.Fatalf("record after the clears: %v", doc)
	}

	r, _ = fakeRun(t, fake, c, "metric", "update", "custom.actor", "-f", writeFile(t, `{"unit":""}`), "-o", "json")
	if r.Err != nil || leaftest.JSON(t, r)["status"] != "unchanged" || puts(fake) != 2 {
		t.Fatalf("empty unit on a custom metric: %v %s", r.Err, r.Stdout)
	}
}

// TestMetricTypePrefixIsRefused: an additional metric name whose type word
// the server does not know is exit 2 on every record leaf with no request
// (the server answers 400 unknown_type_prefix).
func TestMetricTypePrefixIsRefused(t *testing.T) {
	fake, c := fakeClient(t)

	for _, name := range []string{"additional-metrics.boolean_x", "additional-metrics.x"} {
		for _, args := range [][]string{
			{"get", name},
			{"update", name, "-f", writeFile(t, `{"label":"x"}`)},
			{"delete", name, "--dry-run"},
			{"declare", "-f", writeFile(t, `{"name":"`+name+`"}`)},
		} {
			r, n := fakeRun(t, fake, c, append([]string{"metric"}, args...)...)
			if r.Code() != 2 || n != 0 || !strings.Contains(r.Err.Error(), "long, int, double, bool, keyword, string, json") {
				t.Errorf("%v: exit %d, %d requests", args, r.Code(), n)
			}
		}
	}
}

// TestMetricListKeepsRefreshedAt: JSON keeps the server's refreshedAt next
// to the house envelope; the table is unchanged.
func TestMetricListKeepsRefreshedAt(t *testing.T) {
	fake, c := fakeClient(t)

	r, _ := fakeRun(t, fake, c, "metric", "list", "-o", "json")
	if doc := leaftest.JSON(t, r); r.Err != nil || doc["refreshedAt"] != "2026-01-01T00:00:00Z" || doc["truncated"] != false || doc["pagination"] == nil {
		t.Fatalf("json: %v %s", r.Err, r.Stdout)
	}

	r, _ = fakeRun(t, fake, c, "metric", "list")
	if r.Err != nil || strings.Contains(r.Stdout, "2026-01-01") || !strings.Contains(r.Stdout, "custom.actor") {
		t.Fatalf("table: %v %s", r.Err, r.Stdout)
	}
}

// TestTraceFiltersPagingAndNames: the definitions table shows the enum
// values and the number range; paging flags without --values are exit 2
// with no request (the definitions are one document, the server ignores
// them); an unknown or wrongly cased name is exit 5 with the hint; the
// values table has no empty LABEL column.
func TestTraceFiltersPagingAndNames(t *testing.T) {
	fake, c := fakeClient(t)

	r, _ := fakeRun(t, fake, c, "trace", "filters")
	if r.Err != nil || !strings.Contains(r.Stdout, "VALUES") || !strings.Contains(r.Stdout, "GET,POST,PUT") || !strings.Contains(r.Stdout, "100..599") ||
		strings.Contains(r.Stdout, "API TYPES") {
		t.Fatalf("definitions table: %v\n%s", r.Err, r.Stdout)
	}

	for _, flags := range [][]string{{"--page", "2"}, {"--per-page", "1"}, {"--all"}} {
		if rr, n := fakeRun(t, fake, c, append([]string{"trace", "filters"}, flags...)...); rr.Code() != 2 || n != 0 {
			t.Errorf("%v: exit %d, %d requests", flags, rr.Code(), n)
		}
	}

	r, n := fakeRun(t, fake, c, "trace", "filters", "--values", "http_method")
	if r.Code() != 5 || n != 1 || !strings.Contains(hintOf(r), "case-sensitive") {
		t.Fatalf("lower-case name: exit %d, %d requests, hint %q", r.Code(), n, hintOf(r))
	}

	r, _ = fakeRun(t, fake, c, "trace", "filters", "--values", "HTTP_METHOD", "--per-page", "2", "--page", "2")
	if r.Err != nil || strings.Contains(r.Stdout, "LABEL") || !strings.Contains(r.Stdout, "PUT") || strings.Contains(r.Stdout, "GET") {
		t.Fatalf("values page 2: %v\n%s", r.Err, r.Stdout)
	}
}
