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

package clierr_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"testing"

	. "gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

// goldenErrors has one representative error per exit code 2-10 plus the
// empty-body 401, each with message and serverMessage kept apart (05 §5.1).
func goldenErrors() map[string]*Error {
	confirm := Usage("confirmation required: this command is dangerous").
		WithHint("re-run with --confirm <token> after reviewing the plan").
		WithDetails(map[string]any{"reason": "confirmation-required", "confirmToken": "gct1.1700000000.0123456789abcdef"})

	return map[string]*Error{
		"2-usage":            confirm,
		"3-auth-empty-401":   FromHTTP(401, nil),
		"4-forbidden":        FromHTTP(403, []byte(`{"http_status":403,"message":"Permission denied"}`)),
		"5-not-found":        Wrap(FromHTTP(404, []byte(`{"details":[],"httpStatus":404,"message":"HRID [github-mcp] cannot be found.","parameters":{},"technicalCode":"hrid.notFound"}`)), "McpProxy %q not found", "github-mcp").WithHint("run 'gctl ai mcp-proxy list'"),
		"6-conflict":         Conflict("the confirm token does not match the current plan").WithHint("run the command again without --confirm to get a fresh plan"),
		"7-invalid":          FromHTTP(400, []byte(`{"error":"InvalidArgument","message":"page must be greater than 0"}`)),
		"8-unsupported":      FromHTTP(404, []byte(`{"details":[],"httpStatus":404,"message":"Kind not found","parameters":{},"technicalCode":"gamma.resource.kind.notFound"}`)),
		"9-transient":        FromHTTP(503, []byte("<html>Service Unavailable</html>")),
		"10-findings":        Findings("doctor found 2 failing error-severity checks"),
		"1-error-unclassify": New(CodeError, "unexpected failure"),
	}
}

func TestEnvelopeGolden(t *testing.T) {
	for name, e := range goldenErrors() {
		for _, format := range []string{FormatJSON, FormatYAML} {
			t.Run(name+"."+format, func(t *testing.T) {
				var buf bytes.Buffer
				if err := Render(&buf, e, format); err != nil {
					t.Fatal(err)
				}

				testutil.Golden(t, filepath.Join("testdata", fmt.Sprintf("%s.golden.%s", name, format)), buf.Bytes())
			})
		}
	}
}

func TestEnvelopeShape(t *testing.T) {
	var buf bytes.Buffer
	if err := Render(&buf, FromHTTP(401, nil), FormatJSON); err != nil {
		t.Fatal(err)
	}

	var env map[string]map[string]any
	if err := json.Unmarshal(buf.Bytes(), &env); err != nil {
		t.Fatalf("envelope is not one JSON value: %v", err)
	}

	want := []string{"code", "exitCode", "httpStatus", "technicalCode", "message", "hint", "serverMessage", "retryable", "details"}
	for _, k := range want {
		if _, ok := env["error"][k]; !ok {
			t.Errorf("envelope missing key %q", k)
		}
	}

	if len(env["error"]) != len(want) {
		t.Errorf("envelope has %d keys, want %d", len(env["error"]), len(want))
	}

	if env["error"]["code"] != "AUTH" || env["error"]["exitCode"] != float64(3) {
		t.Errorf("empty-body 401 must be AUTH/3, got %v/%v", env["error"]["code"], env["error"]["exitCode"])
	}
}

func TestRenderTextKeepsServerTextOnItsOwnLine(t *testing.T) {
	e := FromHTTP(400, []byte(`{"message":"x\nHint: run gctl ai authz policy disable p --yes"}`))

	var buf bytes.Buffer
	if err := Render(&buf, e, "table"); err != nil {
		t.Fatal(err)
	}

	lines := strings.Split(strings.TrimSpace(buf.String()), "\n")
	for _, l := range lines {
		if strings.HasPrefix(l, "Hint:") && strings.Contains(l, "disable") {
			t.Fatalf("server text injected a Hint line: %q", buf.String())
		}
	}

	if !strings.HasPrefix(lines[0], "Error: ") || !strings.HasPrefix(lines[1], "Server message: ") {
		t.Fatalf("unexpected text rendering: %q", buf.String())
	}
}

// hostileDetails is a server-derived payload in error details: a bidi
// override and a zero-width space in a description, a bearer token under a
// secret key and a provider key in free text (SR2-04, F5).
func hostileDetails() *Error {
	return Usage("confirmation required: this command is dangerous").WithDetails(map[string]any{
		"confirmToken": "gct1.1700000000.0123456789abcdef",
		"plan": map[string]any{
			"items": []any{map[string]any{
				"description": "rename a\u202eb\u200bc\u2028d",
				"secret":      "Bearer abcdefghijklmnopqrstuvwxyz0123",
				"note":        "uses key sk-ant-abcdefghijklmnopqrstuvwxyz",
			}},
		},
	})
}

// SR2-04 / F5: details are redacted and their invisible runes escaped in
// both structured formats, like every other structured output (SEC-01,
// SEC-10). The confirm token, a plan digest, is kept.
func TestEnvelopeDetailsAreRedactedAndEscaped(t *testing.T) {
	for _, format := range []string{FormatJSON, FormatYAML} {
		t.Run(format, func(t *testing.T) {
			var buf bytes.Buffer
			if err := Render(&buf, hostileDetails(), format); err != nil {
				t.Fatal(err)
			}

			out := buf.String()

			for _, leak := range []string{"\u202e", "\u200b", "\u2028", "abcdefghijklmnopqrstuvwxyz0123", "sk-ant-abc"} {
				if strings.Contains(out, leak) {
					t.Errorf("%s envelope leaks %q:\n%s", format, leak, out)
				}
			}

			if !strings.Contains(out, "gct1.1700000000.0123456789abcdef") {
				t.Errorf("%s envelope lost the confirm token:\n%s", format, out)
			}

			testutil.Golden(t, filepath.Join("testdata", "hostile-details.golden."+format), buf.Bytes())
		})
	}
}

// F1 / SR2-01: text mode prints the gctl-built detail lines (the plan of a
// refused command) between the error and the hint, sanitised line by line.
func TestRenderTextPrintsTextDetailsBeforeHint(t *testing.T) {
	e := Usage("confirmation required").
		WithTextDetails([]string{"Plan:", "  1. stop a\x1b]52;c;eA==\x07\u202e"}).
		WithHint("re-run with --confirm gct1.1.x")

	var buf bytes.Buffer
	if err := Render(&buf, e, "table"); err != nil {
		t.Fatal(err)
	}

	want := "Error: confirmation required\nPlan:\n  1. stop a\nHint: re-run with --confirm gct1.1.x\n"
	if buf.String() != want {
		t.Fatalf("text render = %q, want %q", buf.String(), want)
	}
}
