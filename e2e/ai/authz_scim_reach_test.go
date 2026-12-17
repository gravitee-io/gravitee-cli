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
	"fmt"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// A2b.12: why the SCIM positive path (a directory that answers SCIM:
// reachable true, discovered true, a sync that writes principals) has no
// live proof on this stack, re-proved on every write run. Control: the
// server's SCIM client does reach a public host (example.com answers 404,
// so the probe fails with the directory's own status). Repro: a loopback or
// private target is refused before any connection, with the server's
// message that the installation is not configured to reach it (a module
// switch, off on a default install; changing it is a config change the
// suite never makes). The e2e suite may only name example.com and local
// hosts, so no directory the stack can reach exists here. If this test
// starts failing because a local target answers, the stack's switch is on:
// the positive path can then be proved live. Only draft probes are sent
// (nonpersist); the stored connections do not change.
//
// Nor can principals for a purge to delete be written by hand: the server
// refuses any entity source but local and gravitee-catalog (repro: a
// principal with a scim.<slug> source fails; control: the same principal
// with the source local is created, then deleted).
func TestA2b_12_ScimReachControl(t *testing.T) {
	requireWrite(t)

	a212SyncSourceIsReserved(t)

	list := authzBase() + "/scim/connections"
	before := fingerprintJSON(authzRawJSON(t, list))

	for _, c := range []struct {
		name, baseURL, detail string
	}{
		{"control: public host answers", "https://example.com/scim", "answered HTTP 404"},
		{"repro: loopback refused", "http://localhost:9/scim", "local address"},
		{"repro: private address refused", "http://10.0.0.1:9/scim", "not configured to reach"},
	} {
		probe := a212File(t, map[string]any{"baseUrl": c.baseURL, "authType": "BEARER", "token": "dr-e2e-synthetic-" + runID + "-scim-token"})

		out := authzMustJSON(t, "A2b.12", "ai", "authz", "scim", "connection", "test", "-f", probe)
		detail, _ := out["detail"].(string)
		t.Logf("%s: reachable %v, detail %q", c.name, out["reachable"], detail)

		if out["reachable"] != false || !strings.Contains(detail, c.detail) {
			t.Fatalf("%s: reachable %v, detail %q, want reachable false and %q", c.name, out["reachable"], detail, c.detail)
		}

		disc := authzMustJSON(t, "A2b.12", "ai", "authz", "scim", "connection", "discover", "--base-url", c.baseURL)
		t.Logf("%s: discover outcome %v, discovered %v, detail %q", c.name, disc["outcome"], disc["discovered"], disc["detail"])

		if disc["discovered"] != false || disc["outcome"] != "FAILED" {
			t.Fatalf("%s: discover outcome %v, discovered %v", c.name, disc["outcome"], disc["discovered"])
		}
	}

	if fingerprintJSON(authzRawJSON(t, list)) != before {
		t.Fatal("the draft probes changed the stored connections")
	}
}

// a212File writes a JSON document to a temp file.
func a212File(t *testing.T, doc map[string]any) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "probe.json")
	b, _ := json.Marshal(doc)

	if err := os.WriteFile(p, b, 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// a212SyncSourceIsReserved: a manual principal with a SCIM source is
// refused (failed 1, the server's message), the same one with the source
// local is created (control) and deleted.
func a212SyncSourceIsReserved(t *testing.T) {
	t.Helper()

	id := runPrefix() + "12u"
	bulk := authzBase() + "/entities/_bulk"

	t.Cleanup(func() {
		code, _ := rawDoJSON(t, http.MethodPost, authzBase()+"/entities/_bulk-delete", map[string]any{"entityIds": []string{id}})
		t.Logf("cleanup principal: %d", code)
	})

	for _, c := range []struct {
		name, source  string
		created, fail int
		message       string
	}{
		{"repro: a SCIM source is reserved for a sync", "scim." + runPrefix() + "12", 0, 1, "every other source belongs to a sync"},
		{"control: the source local is accepted", "local", 1, 0, ""},
	} {
		entity := map[string]any{"entityId": id, "entityType": "User", "kind": "PRINCIPAL", "source": c.source}

		code, body := rawDoJSON(t, http.MethodPost, bulk, map[string]any{"entities": []any{entity}})

		var res map[string]any
		_ = json.Unmarshal(body, &res)
		t.Logf("%s: %d created %v failed %v", c.name, code, res["created"], res["failed"])

		if code != http.StatusOK || fmt.Sprint(res["created"]) != fmt.Sprint(c.created) || fmt.Sprint(res["failed"]) != fmt.Sprint(c.fail) ||
			!strings.Contains(string(body), c.message) {
			t.Fatalf("%s: %d %s", c.name, code, body)
		}
	}

	if code, _ := rawDoJSON(t, http.MethodPost, authzBase()+"/entities/_bulk-delete", map[string]any{"entityIds": []string{id}}); code != http.StatusOK {
		t.Fatalf("delete the control principal: %d", code)
	}

	if code, _ := rawGet(t, authzBase()+"/entities/"+url.PathEscape(id)); code != http.StatusNotFound {
		t.Fatalf("the control principal is still there: %d", code)
	}
}
