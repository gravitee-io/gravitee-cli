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
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"math/big"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"
)

// edge live tests: W1b.1 (edge reads), W1b.2 and W1b.3 (nonpersist),
// W1b.4 (write). The singleton writes (config apply PUT, set-methods,
// cert enrol/remove) are never sent live (W1b.8: unit tests only).

// w1RequireNonpersist skips unless the run may make non-persisting POSTs.
func w1RequireNonpersist(t *testing.T) {
	t.Helper()
	requireLive(t)

	if proxy.mode != modeNonpersist && proxy.mode != modeWrite {
		t.Skip("pending G0-nonpersist: the run is in readonly mode (E2E_MODE=nonpersist or write)")
	}
}

// w1Count counts the current test's proxied requests with method whose
// path ends with suffix.
func w1Count(t *testing.T, method, suffix string) int {
	t.Helper()

	n := 0

	for _, r := range requestsOf(t) {
		if r.Method == method && strings.HasSuffix(r.Path, suffix) {
			n++
		}
	}

	return n
}

// w1Fingerprint hashes a raw GET body (never printed).
func w1Fingerprint(t *testing.T, path string) string {
	t.Helper()

	status, body := rawGet(t, path)
	if status != http.StatusOK {
		t.Fatalf("raw GET %s: %d", path, status)
	}

	sum := sha256.Sum256(body)

	return hex.EncodeToString(sum[:])
}

func w1File(t *testing.T, content []byte) string {
	t.Helper()

	p := filepath.Join(t.TempDir(), "in")
	if err := os.WriteFile(p, content, 0o600); err != nil {
		t.Fatal(err)
	}

	return p
}

// W1b.1 (edge part): agent templates, edge APIs and platform URLs match raw.
func TestW1b1_EdgeReads(t *testing.T) {
	requireLive(t)

	sandwich(t, func() string {
		var raw []any

		w1RawJSON(t, gammaBase+"/modules/edge/agents", &raw)

		return fmt.Sprint(len(raw))
	}, func() string {
		out, _ := w1CLIJSON(t, "W1b.1", "gctl", []int{0}, "ai", "edge", "agent-template", "list")
		data, _ := out["data"].([]any)

		return fmt.Sprint(len(data))
	})

	sandwich(t, func() string {
		var raw struct {
			MatchingAPIs int `json:"matchingApis"`
		}

		w1RawJSON(t, gammaBase+"/modules/edge/apis?q=%2A", &raw)

		return fmt.Sprint(raw.MatchingAPIs)
	}, func() string {
		out, _ := w1CLIJSON(t, "W1b.1", "gctl", []int{0}, "ai", "edge", "api", "list")
		pg, _ := out["pagination"].(map[string]any)

		return fmt.Sprint(pg["totalCount"])
	})

	for _, args := range [][]string{
		{"ai", "edge", "platform-urls"}, {"ai", "edge", "config", "get"}, {"ai", "edge", "daemon", "get"},
		{"ai", "edge", "daemon-auth", "get"},
	} {
		_, r := w1CLIJSON(t, "W1b.1", "gctl-ro", []int{0}, args...)
		assertNoSecrets(t, r.Stdout, r.Stderr)
	}
}

// W1b.1b: edge api list reads like every other list: a search the server
// caps is one page of a longer list (truncated false, totalCount the
// server's count, a stderr note), never an --all cap.
func TestW1b1b_EdgeAPIListPage(t *testing.T) {
	requireLive(t)

	out, r := w1CLIJSON(t, "W1b.1b", "gctl-ro", []int{0}, "ai", "edge", "api", "list")
	data, _ := out["data"].([]any)
	pg, _ := out["pagination"].(map[string]any)
	total, _ := pg["totalCount"].(float64)

	if out["truncated"] != false {
		t.Fatalf("truncated = %v", out["truncated"])
	}

	if int(total) <= len(data) {
		t.Skipf("external-drift: %d edge APIs fit one search", len(data))
	}

	if !strings.Contains(r.Stderr, "showing "+fmt.Sprint(len(data))+" of "+fmt.Sprint(int(total))) ||
		!strings.Contains(r.Stderr, "--query") {
		t.Fatalf("no paging note (stderr %d bytes)", len(r.Stderr))
	}
}

// W1b.2: apply of the GET body with --dry-run sends _validate only (zero
// PUT) and plans nothing.
func TestW1b2_EdgeApplyDryRunIsANoOp(t *testing.T) {
	w1RequireNonpersist(t)

	get := runCLI(t, "W1b.2", CLIOpts{}, "gctl", "ai", "edge", "config", "get", "-o", "json")
	if get.Code != 0 {
		t.Fatalf("config get exit %d", get.Code)
	}

	before := w1Fingerprint(t, gammaBase+"/modules/edge/configuration")

	plan, r := w1CLIJSON(t, "W1b.2", "gctl", []int{0}, "ai", "edge", "config", "apply", "-f", w1File(t, []byte(get.Stdout)), "--dry-run")
	assertNoSecrets(t, r.Stdout, r.Stderr)

	if items, _ := plan["items"].([]any); len(items) != 0 || plan["kind"] != "Plan" {
		t.Fatalf("the plan of the unchanged configuration has %d item(s)", len(items))
	}

	if w1Count(t, http.MethodPut, "/configuration") != 0 || w1Count(t, http.MethodPost, "/configuration/_validate") != 1 {
		t.Fatalf("want exactly one POST _validate and no PUT")
	}

	if w1Fingerprint(t, gammaBase+"/modules/edge/configuration") != before {
		t.Fatal("the edge configuration changed during a dry run")
	}
}

// w1LeafCertificate makes a self-signed leaf certificate (CA:false,
// clientAuth) for the run; the key never leaves memory.
func w1LeafCertificate(t *testing.T) []byte {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tpl := &x509.Certificate{
		SerialNumber:          big.NewInt(time.Now().UnixNano()),
		Subject:               pkix.Name{CommonName: runPrefix() + "cert"},
		NotBefore:             time.Now().Add(-time.Hour),
		NotAfter:              time.Now().Add(48 * time.Hour),
		KeyUsage:              x509.KeyUsageDigitalSignature,
		ExtKeyUsage:           []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth},
		BasicConstraintsValid: true,
		IsCA:                  false,
	}

	der, err := x509.CreateCertificate(rand.Reader, tpl, tpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	return pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

// W1b.3: cert inspect reads a leaf certificate's identity and changes
// nothing (daemon-authentication fingerprint before == after).
func TestW1b3_CertInspectPersistsNothing(t *testing.T) {
	w1RequireNonpersist(t)

	before := w1Fingerprint(t, gammaBase+"/modules/edge/daemon-authentication")

	out, r := w1CLIJSON(t, "W1b.3", "gctl", []int{0}, "ai", "edge", "daemon-auth", "cert", "inspect", "-f", w1File(t, w1LeafCertificate(t)))
	assertNoSecrets(t, r.Stdout, r.Stderr)

	for _, k := range []string{"thumbprint", "subject", "issuer", "notAfter"} {
		if _, ok := out[k]; !ok {
			t.Fatalf("inspect output lacks %s", k)
		}
	}

	if w1Fingerprint(t, gammaBase+"/modules/edge/daemon-authentication") != before {
		t.Fatal("daemon authentication changed after an inspect")
	}
}

// w1EdgeTemplate returns an agent template id with a default route.
func w1EdgeTemplate(t *testing.T) string {
	t.Helper()

	var templates []struct {
		ID       string `json:"id"`
		Defaults struct {
			Routes []struct {
				Path string `json:"path"`
			} `json:"routes"`
		} `json:"defaults"`
	}

	w1RawJSON(t, gammaBase+"/modules/edge/agents", &templates)

	for _, tpl := range templates {
		if len(tpl.Defaults.Routes) > 0 && tpl.Defaults.Routes[0].Path != "" {
			return tpl.ID
		}
	}

	t.Skip("pending S#: no edge agent template has a default route on this stack")

	return ""
}

// W1b.4: edge api create → get and v2 type → a second create is refused
// with no POST → teardown via the AIM deployable route → 404.
func TestW1b4_EdgeAPICreateLifecycle(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "1"
	args := []string{"ai", "edge", "api", "create", "--name", name, "--context-path", "/" + name, "--agent", w1EdgeTemplate(t)}

	created, r := w1CLIJSON(t, "W1b.4", "gctl", []int{0}, args...)
	assertNoSecrets(t, r.Stdout, r.Stderr)

	id, _ := created["id"].(string)
	if id == "" || created["status"] != "created" {
		t.Fatalf("create output lacks the id or status")
	}

	deletePath := gammaBase + "/modules/aim/deployable/" + url.PathEscape(id) + "?kind=LLM"
	deleted := false

	t.Cleanup(func() {
		if !deleted {
			code, _ := rawDoJSON(t, http.MethodDelete, deletePath, nil)
			t.Logf("cleanup delete: %d", code)
		}
	})

	got, _ := w1CLIJSON(t, "W1b.4", "gctl", []int{0}, "ai", "edge", "api", "get", id)
	if got["name"] != name {
		t.Fatal("edge api get does not return the created name")
	}

	w1AssertEdgeSubscriptions(t, id)

	var v2 struct {
		Type  string `json:"type"`
		State string `json:"state"`
	}

	w1RawJSON(t, v2Base+"/apis/"+url.PathEscape(id), &v2)

	if v2.Type != "LLM_PROXY" || v2.State == "STARTED" {
		t.Fatalf("v2 type %q state %q, want a stopped LLM_PROXY", v2.Type, v2.State)
	}

	posts := w1Count(t, http.MethodPost, "/modules/edge/apis")

	if dup := runCLI(t, "W1b.4", CLIOpts{}, "gctl", append(args, "-o", "json")...); dup.Code != 6 {
		t.Fatalf("a second create with the same name: exit %d, want 6", dup.Code)
	}

	if w1Count(t, http.MethodPost, "/modules/edge/apis") != posts {
		t.Fatal("the refused second create still sent a POST")
	}

	if status, _ := rawDoJSON(t, http.MethodDelete, deletePath, nil); status != http.StatusNoContent && status != http.StatusOK {
		t.Fatalf("teardown delete: %d", status)
	}

	deleted = true

	if status, _ := rawGet(t, v2Base+"/apis/"+url.PathEscape(id)); status != http.StatusNotFound {
		t.Fatalf("read after delete: %d, want 404", status)
	}

	w1NoBlocked(t)
}

// w1NoBlocked fails when the fence blocked a request of this test.
func w1NoBlocked(t *testing.T) {
	t.Helper()

	for _, rec := range requestsOf(t) {
		if rec.Blocked {
			t.Fatalf("the fence blocked %s %s", rec.Method, rec.Path)
		}
	}
}

// w1AssertEdgeSubscriptions (W1b.4b): `edge api subscriptions` of the run's
// edge API and its auto-created plan exits 0 under gctl-ro and lists what
// the raw GET lists (sandwich); a plan id that is not one of the API's plans
// exits 5 (the raw route answers 200 [] for it).
func w1AssertEdgeSubscriptions(t *testing.T, apiID string) {
	t.Helper()

	var items []struct {
		Plans []struct {
			ID string `json:"id"`
		} `json:"plans"`
	}

	w1RawJSON(t, gammaBase+"/modules/edge/apis/"+url.PathEscape(apiID), &items)

	if len(items) != 1 || len(items[0].Plans) == 0 || items[0].Plans[0].ID == "" {
		t.Fatal("the run's edge API has no plan in the raw edge GET")
	}

	w1SandwichSubscriptions(t, "W1b.4", apiID, items[0].Plans[0].ID)

	// The run's API id doubles as an id that is no plan of the API.
	var none []any
	if status, body := rawGet(t, w1SubscriptionsPath(apiID, apiID)); status != http.StatusOK || json.Unmarshal(body, &none) != nil || len(none) != 0 {
		t.Fatalf("control: the raw subscriptions of an unknown plan answered %d with %d bytes, not 200 and an empty array", status, len(body))
	}

	if r := runCLI(t, "W1b.4", CLIOpts{}, "gctl-ro", "ai", "edge", "api", "subscriptions", apiID, apiID, "-o", "json"); r.Code != 5 || r.Stdout != "" {
		t.Fatalf("edge api subscriptions of an unknown plan: exit %d, want 5 and empty stdout", r.Code)
	}
}

func w1SubscriptionsPath(apiID, planID string) string {
	return gammaBase + "/modules/edge/apis/" + url.PathEscape(apiID) + "/plans/" + url.PathEscape(planID) + "/subscriptions"
}

// w1SubscriptionIDs returns the sorted subscriptionId list of a bare array
// or of the list envelope's data.
func w1SubscriptionIDs(v any) string {
	if m, ok := v.(map[string]any); ok {
		v = m["data"]
	}

	arr, ok := v.([]any)
	if !ok {
		return "not-a-list"
	}

	ids := make([]string, 0, len(arr))

	for _, it := range arr {
		m, _ := it.(map[string]any)
		id, _ := m["subscriptionId"].(string)
		ids = append(ids, id)
	}

	sort.Strings(ids)

	return strings.Join(ids, ",")
}

// w1SandwichSubscriptions compares the CLI's subscription ids (gctl-ro, list
// envelope) with the raw route's, and returns how many there are.
func w1SandwichSubscriptions(t *testing.T, id, apiID, planID string) int {
	t.Helper()

	n := 0

	sandwich(t, func() string {
		var raw any

		w1RawJSON(t, w1SubscriptionsPath(apiID, planID), &raw)

		return w1SubscriptionIDs(raw)
	}, func() string {
		r := runCLI(t, id, CLIOpts{}, "gctl-ro", "ai", "edge", "api", "subscriptions", apiID, planID, "-o", "json")
		if r.Code != 0 {
			t.Fatalf("edge api subscriptions: exit %d", r.Code)
		}

		assertNoSecrets(t, r.Stdout, r.Stderr)

		var out map[string]any
		if err := json.Unmarshal([]byte(r.Stdout), &out); err != nil {
			t.Fatal("edge api subscriptions: stdout is not the list envelope")
		}

		pg, _ := out["pagination"].(map[string]any)
		data, _ := out["data"].([]any)
		n = len(data)

		if pg["totalCount"] != float64(n) {
			t.Fatalf("pagination.totalCount %v, data holds %d", pg["totalCount"], n)
		}

		return w1SubscriptionIDs(out)
	})

	return n
}

// W1b.4c (read only): `edge api subscriptions` of an existing plan that has
// subscriptions lists exactly the raw subscription ids, so the live proof is
// not only an empty list (a run's keyless plan has none). Nothing is written.
func TestW1b4c_EdgeSubscriptionsNonEmpty(t *testing.T) {
	requireLive(t)

	var list struct {
		Items []struct {
			ID    string `json:"id"`
			Plans []struct {
				ID           string `json:"id"`
				SecurityType string `json:"securityType"`
			} `json:"plans"`
		} `json:"items"`
	}

	w1RawJSON(t, gammaBase+"/modules/edge/apis?q=%2A", &list)

	for _, api := range list.Items {
		for _, p := range api.Plans {
			if p.SecurityType == "key-less" {
				continue
			}

			var raw []any

			w1RawJSON(t, w1SubscriptionsPath(api.ID, p.ID), &raw)

			if len(raw) == 0 {
				continue
			}

			if n := w1SandwichSubscriptions(t, "W1b.4c", api.ID, p.ID); n == 0 {
				t.Fatal("the CLI listed no subscription of a plan the raw route lists some for")
			}

			r := runCLI(t, "W1b.4c", CLIOpts{}, "gctl-ro", "ai", "edge", "api", "subscriptions", api.ID, p.ID)
			if r.Code != 0 || !strings.HasPrefix(r.Stdout, "SUBSCRIPTION ID") {
				t.Fatalf("table output: exit %d, header missing", r.Code)
			}

			if w1Count(t, http.MethodGet, "/modules/edge/apis/"+api.ID) == 0 {
				t.Fatal("the CLI did not read the API before its subscriptions")
			}

			w1NoBlocked(t)

			return
		}
	}

	t.Skip("pending S#: no edge API plan on this stack has a subscription")
}
