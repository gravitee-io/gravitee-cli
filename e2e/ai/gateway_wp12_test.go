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
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"
)

// Gateway data-plane calls (owner decision N3, amendment 2026-12-14): only POSTs to
// a context path of this run (/dr-e2e-<runid8>-…), only to a loopback
// gateway, never with the management token, and each one is recorded in
// the run's request log (requests.ndjson) under the "gateway:" prefix. A
// call outside the fence is a FENCE-VIOLATION and fails the run.

// gatewayBase is E2E_GATEWAY_URL, default http://localhost:8082.
func gatewayBase(t *testing.T) string {
	t.Helper()

	base := strings.TrimRight(os.Getenv("E2E_GATEWAY_URL"), "/")
	if base == "" {
		base = "http://localhost:8082"
	}

	u, err := url.Parse(base)
	if err != nil || (u.Hostname() != "localhost" && u.Hostname() != "127.0.0.1") {
		t.Fatal("E2E_GATEWAY_URL must be a loopback URL")
	}

	return base
}

func gatewayRecord(t *testing.T, rec ProxyRecord) {
	rec.Time, rec.Test = time.Now().UTC().Format(time.RFC3339Nano), t.Name()

	proxy.mu.Lock()
	defer proxy.mu.Unlock()

	proxy.log = append(proxy.log, rec)
	if rec.Blocked {
		proxy.violations = append(proxy.violations, rec)
	}
}

// gatewayPost sends one JSON POST to ctxPath on the gateway.
func gatewayPost(t *testing.T, ctxPath string, headers map[string]string, body any) (int, []byte) {
	t.Helper()

	status, _, out := gatewayCall(t, ctxPath, headers, body)

	return status, out
}

// gatewayCall is gatewayPost that also returns the response headers (the
// X-Gravitee-Transaction-Id and X-Gravitee-Request-Id of the call).
func gatewayCall(t *testing.T, ctxPath string, headers map[string]string, body any) (int, http.Header, []byte) {
	t.Helper()

	rec := ProxyRecord{Method: http.MethodPost, Path: "gateway:" + ctxPath}

	segs, ok := cleanSegments(ctxPath)
	if !ok || proxy.mode != modeWrite || !strings.HasPrefix(segs[0], runPrefix()) {
		rec.Blocked, rec.Status = true, http.StatusForbidden
		gatewayRecord(t, rec)
		t.Fatalf("gateway call outside the run's context paths (FENCE-VIOLATION)")
	}

	payload, _ := json.Marshal(body)

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, gatewayBase(t)+ctxPath, bytes.NewReader(payload))
	if err != nil {
		t.Fatal("invalid gateway request")
	}

	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json, text/event-stream")

	for k, v := range headers {
		req.Header.Set(k, v)
	}

	resp, err := rawClient.Do(req)
	if err != nil {
		rec.Status = 0
		gatewayRecord(t, rec)

		return 0, nil, nil
	}
	defer resp.Body.Close()

	out, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	rec.Status = resp.StatusCode
	gatewayRecord(t, rec)

	return resp.StatusCode, resp.Header, out
}
