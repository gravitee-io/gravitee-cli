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

package ai

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
)

var declarativeToken = regexp.MustCompile(`gct1\.\d+\.[0-9a-f]{16}`)

// The apply Subscription escalation over
// HTTP against the gammafake Automation routes (recorded 4.14.3 404s).
// The API of the subscription is not in the manifests and the fake does
// not have it, so its plan's validation cannot be read: the item is
// dangerous.
func TestDeclarativeSubscriptionEscalationOnTheFake(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "sub.yaml")

	if err := os.WriteFile(file, []byte("kind: Subscription\napiHrid: api-1\nhrid: sub-1\napplicationHrid: app-1\nplanHrid: plan-1\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	d := runOnFake(t, "diff", "-f", file, "-o", "json")
	if d.code != 0 {
		t.Fatalf("diff exit %d\n%s", d.code, d.out)
	}

	var res struct {
		Tier  string `json:"tier"`
		Items []struct {
			Kind        string   `json:"kind"`
			Action      string   `json:"action"`
			Tier        string   `json:"tier"`
			TierReasons []string `json:"tierReasons"`
		} `json:"items"`
	}

	if err := json.Unmarshal([]byte(d.out), &res); err != nil || len(res.Items) != 1 {
		t.Fatalf("diff output: %v\n%s", err, d.out)
	}

	it := res.Items[0]
	if it.Action != "create" || it.Tier != "dangerous" || !strings.Contains(strings.Join(it.TierReasons, "\n"), "gctl cannot read") {
		t.Fatalf("item %+v", it)
	}

	var gets []string
	for _, r := range d.fake.Requests() {
		gets = append(gets, r.Method+" "+r.Path)
	}

	if want := "GET /automation/organizations/DEFAULT/environments/DEFAULT/apis/api-1"; !contains(gets, want) || len(d.fake.MutatingRequests()) != 0 {
		t.Fatalf("requests %v, want %s and no write", gets, want)
	}

	// Without a token nothing is sent; with the dry run's token the PUT goes.
	if r := runOnFake(t, "apply", "-f", file, "-o", "json"); r.code != 2 || len(r.fake.MutatingRequests()) != 0 {
		t.Fatalf("unconfirmed apply: exit %d, writes %v", r.code, r.fake.MutatingRequests())
	}

	dry := runOnFake(t, "apply", "-f", file, "--dry-run", "-o", "json")

	token := declarativeToken.FindString(dry.out)
	if dry.code != 0 || token == "" || len(dry.fake.MutatingRequests()) != 0 {
		t.Fatalf("dry run: exit %d, token %t, writes %v", dry.code, token != "", dry.fake.MutatingRequests())
	}

	ok := runOnFake(t, "apply", "-f", file, "--confirm", token, "-o", "json")

	var puts []string
	for _, r := range ok.fake.MutatingRequests() {
		puts = append(puts, r.Method+" "+r.Path)
	}

	if want := []string{http.MethodPut + " /automation/organizations/DEFAULT/environments/DEFAULT/apis/api-1/subscriptions"}; ok.code != 0 ||
		strings.Join(puts, "\n") != strings.Join(want, "\n") {
		t.Fatalf("confirmed apply: exit %d, writes %v\n%s", ok.code, puts, ok.out)
	}
}

// The proxy bundle template is printed, names a PROXY API and its plan,
// and needs only a read of the module list.
func TestDeclarativeProxyBundleOnTheFake(t *testing.T) {
	r := runOnFake(t, "bundle", "init", "--template", "proxy", "--name", "team-a")
	if r.code != 0 || !strings.Contains(r.out, "type: PROXY") || !strings.Contains(r.out, "planHrid: team-a-proxy-plan") {
		t.Fatalf("exit %d\n%s", r.code, r.out)
	}

	if len(r.fake.MutatingRequests()) != 0 {
		t.Fatalf("bundle init wrote %v", r.fake.MutatingRequests())
	}
}
