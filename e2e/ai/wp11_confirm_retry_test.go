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
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/aiop"
	"gravitee.io/gctl/internal/clierr"
)

// WP11-SEC-R1-02: wp11Confirmed mints a fresh token after a host sleep only
// for the confirm-token expiry; a read-back mismatch after the write (also
// exit 6), any other exit code or a text stderr is reported, never retried
// (a non-idempotent D leaf would write twice).
func TestWP11ConfirmedRetriesOnlyAnExpiredToken(t *testing.T) {
	render := func(e error) string {
		var buf bytes.Buffer
		if err := clierr.Render(&buf, clierr.Classify(e), clierr.FormatJSON); err != nil {
			t.Fatal(err)
		}

		return buf.String()
	}

	expired := render(clierr.Conflict("the confirm token has expired"))

	for name, c := range map[string]struct {
		r    Result
		want bool
	}{
		"expired token":      {Result{Code: 6, Stderr: expired}, true},
		"read-back mismatch": {Result{Code: 6, Stderr: render(aiop.Mismatch("status", "ACCEPTED", "PENDING"))}, false},
		"token mismatch":     {Result{Code: 6, Stderr: render(clierr.Conflict("the confirm token does not match the current plan or target"))}, false},
		"other exit code":    {Result{Code: 9, Stderr: expired}, false},
		"text stderr":        {Result{Code: 6, Stderr: "Error: the confirm token has expired"}, false},
	} {
		if got := tokenExpired(c.r); got != c.want {
			t.Errorf("%s: %v, want %v", name, got, c.want)
		}
	}

	// The message matched is the one internal/aicmd renders for an expired
	// token: a rewording there must update tokenExpired.
	src, err := os.ReadFile(filepath.Join("..", "..", "internal", "aicmd", "confirm.go"))
	if err != nil || !strings.Contains(string(src), `clierr.Conflict("the confirm token has expired")`) {
		t.Fatalf("internal/aicmd/confirm.go no longer renders the expiry message tokenExpired matches: %v", err)
	}
}
