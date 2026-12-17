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
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"encoding/json"
)

// runCLIStdin is runCLI with a stdin (for --secret-stdin). Same isolated
// environment, same safety proxy, same evidence line.
func runCLIStdin(t *testing.T, acceptanceID, stdin string, args ...string) Result {
	t.Helper()

	tag := fmt.Sprintf("dr-e2e-%s-t%d", runID, tagCounter.Add(1))
	proxy.Tag(tag, t.Name())

	env := []string{"PATH=" + os.Getenv("PATH"), "HOME=" + t.TempDir(), "GCTL_AGENT=" + tag,
		"GCTL_APIM_URL=" + proxy.URL(), "GCTL_APIM_TOKEN=" + liveToken}

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()

	cmd := exec.CommandContext(ctx, filepath.Join(binDir, "gctl"), args...)
	cmd.Env = env
	cmd.Stdin = strings.NewReader(stdin)

	var stdout, stderr bytes.Buffer

	cmd.Stdout, cmd.Stderr = &stdout, &stderr

	start := time.Now()
	err := cmd.Run()
	res := Result{Stdout: stdout.String(), Stderr: stderr.String()}

	var exitErr *exec.ExitError

	switch {
	case err == nil:
	case errors.As(err, &exitErr):
		res.Code = exitErr.ExitCode()
	default:
		t.Fatalf("run gctl: %v", err)
	}

	writeEvidence(t, acceptanceID, "gctl", args, res, time.Since(start))

	return res
}

// TestO12_5_ESMConnectionRoundTrip: create with --secret-stdin (a
// synthetic secret; no Kafka is reached) → read back without the secret →
// member list → a no-op update sends no PUT → delete (D).
func TestO12_5_ESMConnectionRoundTrip(t *testing.T) {
	requireWrite(t)

	name := runPrefix() + "5"
	secret := "dr-e2e-synthetic-" + runID + "-not-a-real-password"
	body := map[string]any{
		"name": name, "description": "gctl ai e2e; deleted by its run",
		"target":   map[string]any{"type": "DIRECT_BROKER", "bootstrapServers": "broker.example.com:9092"},
		"security": map[string]any{"protocol": "SASL_PLAINTEXT", "sasl": map[string]any{"mechanism": map[string]any{"type": "PLAIN", "username": "dr-e2e"}}},
	}

	r := runCLIStdin(t, "O12.5", secret+"\n", "ai", "esm", "connection", "create", "-f", observeFile(t, body), "--secret-stdin", "-o", "json")
	if r.Code != 0 {
		t.Fatalf("create: exit %d %q", r.Code, firstLine(r.Stderr))
	}

	if strings.Contains(r.Stdout+r.Stderr, secret) {
		t.Fatal("the secret reached the output")
	}

	assertNoSecrets(t, r.Stdout, r.Stderr)

	var doc map[string]any
	_ = json.Unmarshal([]byte(r.Stdout), &doc)

	id, _ := doc["id"].(string)
	if doc["status"] != "created" || id == "" {
		t.Fatalf("create: %v", doc["status"])
	}

	proxy.Register(id)
	path := gammaBase + "/modules/esm/kafka-explorer/connections/" + url.PathEscape(id)

	t.Cleanup(func() {
		if status, _ := rawGet(t, path); status == http.StatusOK {
			code, _ := rawDoJSON(t, http.MethodDelete, path, nil)
			t.Logf("cleanup delete connection: %d", code)
		}
	})

	got, gr := observeCLI(t, "O12.5", "esm", "connection", "get", id)
	if got["name"] != name || strings.Contains(gr.Stdout, secret) {
		t.Fatalf("read back: name matches %v", got["name"] == name)
	}

	if _, raw := rawGet(t, path); bytes.Contains(raw, []byte(secret)) {
		t.Fatal("the server returns the stored secret")
	}

	observeConnectionGetMatchesRaw(t, id, path)

	observeListFinds(t, "O12.5", gammaBase+esmBase+"/connections", name, id, "esm", "connection", "list")

	// The name is taken: a second create is refused before any POST, with
	// the secret again and without it (a stored secret is never comparable).
	createFile := observeFile(t, body)
	observeRefusedCreate(t, "O12.5", secret+"\n", "esm", "connection", "create", "-f", createFile, "--secret-stdin")
	observeRefusedCreate(t, "O12.5", "", "esm", "connection", "create", "-f", createFile)

	observeCLI(t, "O12.5", "esm", "member", "list", id)
	observeCLI(t, "O12.5", "esm", "group", "list", id)
	observePermissions(t, "O12.5", path, id)

	mark := len(requestsOf(t))
	if doc, _ = observeCLI(t, "O12.5", "esm", "connection", "update", id, "-f", observeFile(t, map[string]any{"name": name})); doc["status"] != "unchanged" {
		t.Fatalf("no-op update: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("no-op update sent %d PUTs", n)
	}

	observeConnectionUpdates(t, id, path, secret)

	observeRefusedRun(t, "O12.5", 2, []string{http.MethodDelete}, "esm", "connection", "delete", id)

	token, tier := observeToken(t, "O12.5", "esm", "connection", "delete", id)
	if tier != "dangerous" {
		t.Fatalf("delete tier %q", tier)
	}

	if doc, _ = observeCLI(t, "O12.5", "esm", "connection", "delete", id, "--confirm", token); doc["status"] != "deleted" {
		t.Fatalf("delete: %v", doc["status"])
	}

	if status, _ := rawGet(t, path); status != http.StatusNotFound {
		t.Fatalf("after delete: %d", status)
	}

	observeDeleteAgain(t, "O12.5", "esm", "connection", "delete", id)
	observeExplorerOnAGoneConnection(t, id)
	assertNoFenceBlocks(t)
}

// observeConnectionUpdates: retargeting stored credentials is dangerous
// (refused without its token, no PUT); a description-only update stays a
// write and records what the server does with a security block sent
// without the password (live probe).
func observeConnectionUpdates(t *testing.T, id, path, secret string) {
	t.Helper()

	retarget := observeFile(t, map[string]any{"target": map[string]any{"type": "DIRECT_BROKER", "bootstrapServers": "other.example.com:9092"}})
	if _, tier := observeToken(t, "O12.5", "esm", "connection", "update", id, "-f", retarget); tier != "dangerous" {
		t.Fatalf("retarget tier %q, want dangerous", tier)
	}

	mark := len(requestsOf(t))
	if r := runCLI(t, "O12.5", CLIOpts{}, "gctl", "ai", "esm", "connection", "update", id, "-f", retarget, "-o", "json"); r.Code != 2 {
		t.Fatalf("retarget without a token: exit %d, want 2", r.Code)
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 0 {
		t.Fatalf("refused retarget sent %d PUTs", n)
	}

	// A description-only update (W) sends the security block as read,
	// without the password the server never returns.
	if _, tier := observeToken(t, "O12.5", "esm", "connection", "update", id, "-f", observeFile(t, map[string]any{"description": "gctl ai e2e; updated"})); tier != "write" {
		t.Fatalf("description update tier %q, want write", tier)
	}

	// The write reads back every field it sent: exit 0, one PUT,
	// the raw description is the new one; a re-run is "unchanged", 0 PUT.
	describe := []string{"esm", "connection", "update", id, "-f", observeFile(t, map[string]any{"description": "gctl ai e2e; updated"})}

	mark = len(requestsOf(t))
	if doc, _ := observeCLI(t, "O12.5", describe...); doc["status"] != "updated" {
		t.Fatalf("description update: %v", doc["status"])
	}

	if doc, _ := observeCLI(t, "O12.5", describe...); doc["status"] != "unchanged" {
		t.Fatalf("description update again: %v", doc["status"])
	}

	if n := methodsSince(t, mark, http.MethodPut); n != 1 {
		t.Fatalf("description updates sent %d PUTs, want 1", n)
	}

	_, raw := rawGet(t, path)

	var stored struct {
		Security struct {
			SASL struct {
				Mechanism map[string]any `json:"mechanism"`
			} `json:"sasl"`
		} `json:"security"`
	}

	_ = json.Unmarshal(raw, &stored)

	keys := make([]string, 0, len(stored.Security.SASL.Mechanism))
	for k := range stored.Security.SASL.Mechanism {
		keys = append(keys, k)
	}

	sort.Strings(keys)
	t.Logf("After the update, mechanism keys %v, password returned %v", keys, bytes.Contains(raw, []byte(secret)))

	var desc struct {
		Description string `json:"description"`
	}

	if json.Unmarshal(raw, &desc) != nil || desc.Description != "gctl ai e2e; updated" {
		t.Fatal("description update: the raw description is not the new one")
	}

	observeConnectionRetarget(t, id, path, secret)
}
