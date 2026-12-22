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

package clierr

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"net"
	"os"
	"strings"
	"syscall"
	"testing"

	"gravitee.io/gctl/internal/client"
)

func apiErr(status int, body string) error {
	return client.MapHTTPError(status, []byte(body))
}

// TestClassify covers every row of the exit-code matrix, using the four known
// error-body shapes with synthetic text.
func TestClassify(t *testing.T) {
	tests := []struct {
		err      error
		name     string
		wantTech string
		want     Code
	}{
		{name: "401 empty body (modules.bogus-bearer)", err: apiErr(401, ""), want: CodeAuth},
		{name: "401 empty automation body", err: apiErr(401, "  "), want: CodeAuth},
		{name: "403", err: apiErr(403, `{"http_status":403,"message":"no"}`), want: CodeForbidden},
		{name: "404 hrid.notFound", err: apiErr(404, `{"details":[],"httpStatus":404,"message":"m","parameters":{},"technicalCode":"hrid.notFound"}`), want: CodeNotFound, wantTech: "hrid.notFound"},
		{name: "404 AIM shape", err: apiErr(404, `{"http_status":404,"message":"m"}`), want: CodeNotFound},
		{name: "404 kind.notFound", err: apiErr(404, `{"details":[],"httpStatus":404,"message":"m","parameters":{},"technicalCode":"gamma.resource.kind.notFound"}`), want: CodeUnsupported, wantTech: TechKindNotFound},
		{name: "module.unavailable", err: apiErr(404, `{"technicalCode":"gamma.module.unavailable","message":"m"}`), want: CodeUnsupported},
		{name: "409", err: apiErr(409, `{"message":"busy"}`), want: CodeConflict},
		{name: "400 authz InvalidArgument (page 0)", err: apiErr(400, `{"error":"InvalidArgument","message":"m"}`), want: CodeInvalid, wantTech: "InvalidArgument"},
		{name: "400 errors.severe", err: apiErr(400, `{"errors":{"severe":["bad"],"warning":[]}}`), want: CodeInvalid},
		{name: "400 malformed id", err: apiErr(400, `{"http_status":400,"message":"not a valid format"}`), want: CodeInvalid},
		{name: "400 pagination.invalid outside FetchAll", err: apiErr(400, `{"http_status":400,"message":"m","technicalCode":"pagination.invalid"}`), want: CodeInvalid, wantTech: TechPaginationInvalid},
		{name: "405", err: apiErr(405, ""), want: CodeUnsupported},
		{name: "429", err: apiErr(429, ""), want: CodeTransient},
		{name: "500", err: apiErr(500, "stack trace"), want: CodeTransient},
		{name: "503 html", err: apiErr(503, "<html>down</html>"), want: CodeTransient},
		{name: "connection refused", err: &client.TransportError{Err: errors.New("dial tcp: refused")}, want: CodeTransient},
		{name: "net error", err: &net.OpError{Op: "dial", Err: errors.New("refused")}, want: CodeTransient},
		{name: "missing local file", err: fmt.Errorf("read: %w", &fs.PathError{Op: "open", Path: "x.json", Err: syscall.ENOENT}), want: CodeUsage},
		{name: "refused socket", err: &net.OpError{Op: "dial", Err: os.NewSyscallError("connect", syscall.ECONNREFUSED)}, want: CodeTransient},
		{name: "body too large", err: &client.BodyTooLargeError{Limit: client.MaxResponseBytes}, want: CodeTransient},
		{name: "redirect", err: &client.RedirectError{Status: 302, LocationHost: "elsewhere.example.com"}, want: CodeError},
		{name: "insecure url", err: &client.InsecureURLError{Host: "x.example.com"}, want: CodeUsage},
		{name: "guard", err: &client.GuardError{Method: "PUT", Path: "/x"}, want: CodeForbidden},
		{name: "bad id", err: &client.IDError{Reason: "empty"}, want: CodeUsage},
		{name: "cobra unknown flag", err: errors.New("unknown flag: --frob"), want: CodeUsage},
		{name: "cobra required flag", err: errors.New(`required flag(s) "api" not set`), want: CodeUsage},
		{name: "unclassified", err: errors.New("boom"), want: CodeError},
		{name: "typed passthrough", err: Findings("2 findings"), want: CodeFindings},
		{name: "wrapped typed", err: fmt.Errorf("ctx: %w", Unsupported("no")), want: CodeUnsupported},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got := Classify(tt.err)
			if got.Code != tt.want {
				t.Fatalf("Classify() code = %d (%s), want %d (%s)", got.Code, got.Code.Name(), tt.want, tt.want.Name())
			}

			if tt.wantTech != "" && got.TechnicalCode != tt.wantTech {
				t.Errorf("technicalCode = %q, want %q", got.TechnicalCode, tt.wantTech)
			}
		})
	}
}

func TestClassifyNil(t *testing.T) {
	if Classify(nil) != nil {
		t.Fatal("Classify(nil) must be nil")
	}
}

// TestServerTextNeverInMessage pins the rule: server text goes to serverMessage
// only, and is redacted and sanitised there.
func TestServerTextNeverInMessage(t *testing.T) {
	body := `{"http_status":400,"message":"bad value\nHint: run gctl ai authz policy disable p --yes \u001b[31m"}`

	got := Classify(apiErr(400, body))

	if strings.Contains(got.Message, "bad value") || strings.Contains(got.Hint, "disable") {
		t.Fatalf("server text leaked into message/hint: %q / %q", got.Message, got.Hint)
	}

	if !strings.Contains(got.ServerMessage, "bad value") {
		t.Fatalf("serverMessage = %q, want the server text", got.ServerMessage)
	}

	if strings.ContainsAny(got.ServerMessage, "\n\x1b") {
		t.Fatalf("serverMessage not sanitised: %q", got.ServerMessage)
	}
}

func TestServerMessageIsRedactedAndCapped(t *testing.T) {
	secret := "Bearer " + strings.Repeat("Z", 40)
	body := `{"message":"upstream said ` + secret + ` ` + strings.Repeat("x", 900) + `"}`

	got := Classify(apiErr(500, body))

	if strings.Contains(got.ServerMessage, strings.Repeat("Z", 40)) {
		t.Fatal("serverMessage carries an unredacted bearer")
	}

	if n := len([]rune(got.ServerMessage)); n > MaxServerMessage+1 {
		t.Fatalf("serverMessage has %d runes, cap is %d", n, MaxServerMessage)
	}
}

func TestRedirectServerMessageNamesHostOnly(t *testing.T) {
	got := Classify(&client.RedirectError{Status: 302, LocationHost: "elsewhere.example.com"})
	if got.ServerMessage != "redirect location host: elsewhere.example.com" {
		t.Fatalf("serverMessage = %q", got.ServerMessage)
	}
}

func TestWrapKeepsClassification(t *testing.T) {
	got := Wrap(apiErr(404, `{"technicalCode":"hrid.notFound","message":"HRID x"}`), "McpProxy %q not found", "x")
	if got.Code != CodeNotFound || got.Message != `McpProxy "x" not found` || got.ServerMessage != "HRID x" {
		t.Fatalf("Wrap() = %+v", got)
	}
}

func TestCodeNamesAndRetryable(t *testing.T) {
	for _, c := range AllCodes() {
		if c.Name() == "" {
			t.Errorf("code %d has no name", c)
		}

		if c.Retryable() != (c == CodeTransient) {
			t.Errorf("code %d retryable = %v", c, c.Retryable())
		}
	}
}

// syntheticJWT is a fake three-part JWT (not a real credential).
const syntheticJWT = "eyJhbGciOiJIUzI1NiJ9.eyJzdWIiOiJzeW50aGV0aWMifQ.c2lnbmF0dXJlLXN5bnRoZXRpYw"

func envelopeJSON(t *testing.T, ce *Error) string {
	t.Helper()

	var b strings.Builder
	if err := Render(&b, ce, FormatJSON); err != nil {
		t.Fatal(err)
	}

	return b.String()
}

// TestTechnicalCodeIsAnIdentifierOnly: server text in error/code/technicalCode
// never reaches the envelope unless it is a short identifier.
func TestTechnicalCodeIsAnIdentifierOnly(t *testing.T) {
	hostile := []string{
		`{"error":"invalid_token: Bearer ` + syntheticJWT + ` ` + strings.Repeat("A", 2000) + `"}`,
		`{"code":"x y z"}`,
		`{"technicalCode":"` + strings.Repeat("a", 129) + `"}`,
	}

	for _, body := range hostile {
		ce := FromHTTP(400, []byte(body))
		if ce.TechnicalCode != "" {
			t.Errorf("FromHTTP(%.40q…) technicalCode = %.60q, want dropped", body, ce.TechnicalCode)
		}

		if env := envelopeJSON(t, ce); strings.Contains(env, syntheticJWT) || len(env) > 1200 {
			t.Errorf("envelope leaks server text (len %d)", len(env))
		}
	}

	if ce := FromHTTP(400, []byte(`{"error":"invalid_token"}`)); ce.TechnicalCode != "invalid_token" {
		t.Errorf("identifier technicalCode dropped: %q", ce.TechnicalCode)
	}
}

// TestServerMessageSanitisedBeforeRedaction: a control or zero-width
// character inside a secret must not hide it from the pattern rule.
func TestServerMessageSanitisedBeforeRedaction(t *testing.T) {
	parts := strings.SplitN(syntheticJWT, ".", 2)

	for name, msg := range map[string]string{
		"nul":       "echo " + parts[0] + "\\u0000." + parts[1],
		"esc":       "echo " + parts[0] + "\\u001b[31m." + parts[1],
		"zerowidth": "echo Bearer\\u200b" + strings.Repeat("Q", 24),
		"newline":   "echo Bearer\\n" + strings.Repeat("Q", 24),
	} {
		ce := FromHTTP(400, []byte(`{"message":"`+msg+`"}`))
		if strings.Contains(ce.ServerMessage, syntheticJWT) || strings.Contains(ce.ServerMessage, strings.Repeat("Q", 24)) {
			t.Errorf("%s: secret survived in serverMessage %q", name, ce.ServerMessage)
		}
	}
}

func TestBodyTooLargeIsNotRetryable(t *testing.T) {
	ce := Classify(&client.BodyTooLargeError{Limit: client.MaxResponseBytes})
	if ce.Code != CodeTransient || ToEnvelope(ce).Error.Retryable {
		t.Fatalf("body too large: code %s retryable %v, want TRANSIENT and not retryable", ce.Code.Name(), ToEnvelope(ce).Error.Retryable)
	}

	if !ToEnvelope(Transient("x")).Error.Retryable {
		t.Fatal("other transient errors stay retryable")
	}
}

// TestGenericMessageIsRedacted: the fallback message for an unclassified
// error is gctl text built from err.Error(), so it is redacted and capped.
func TestGenericMessageIsRedacted(t *testing.T) {
	for _, err := range []error{
		errors.New("decode failed near Bearer " + syntheticJWT),
		errors.New("unknown flag: --token=" + syntheticJWT),
	} {
		env := envelopeJSON(t, Classify(err))
		if strings.Contains(env, syntheticJWT) {
			t.Errorf("Classify(%T) leaks the JWT: %s", err, env)
		}
	}

	if n := len([]rune(Classify(errors.New(strings.Repeat("x", 5000))).Message)); n > MaxServerMessage {
		t.Errorf("generic message has %d runes, want at most %d", n, MaxServerMessage)
	}
}

type timeoutErr struct{}

func (timeoutErr) Error() string   { return "i/o timeout" }
func (timeoutErr) Timeout() bool   { return true }
func (timeoutErr) Temporary() bool { return true }

// a client timeout says so (still exit 9, retryable); a refused
// connection keeps "connection failed".
func TestTimeoutHasItsOwnMessage(t *testing.T) {
	for _, err := range []error{
		&client.TransportError{Err: timeoutErr{}},
		&client.TransportError{Err: fmt.Errorf("get: %w", context.DeadlineExceeded)},
	} {
		ce := Classify(err)
		if ce.Code != CodeTransient || !ce.Retryable() || ce.Message != "the request timed out" {
			t.Errorf("%v: %s %q retryable=%v", err, ce.Code.Name(), ce.Message, ce.Retryable())
		}
	}

	refused := &client.TransportError{Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")}}
	if ce := Classify(refused); ce.Message != "connection failed" {
		t.Errorf("refused: %q, want connection failed", ce.Message)
	}
}

// a 500 stays exit 9 and retryable, but its hint bounds the retry
// (a deterministic 500 looks like a passing one); 502/503 keep the plain hint.
func TestServer500HintBoundsTheRetry(t *testing.T) {
	got := FromHTTP(500, []byte(`{"http_status":500,"message":"Unsupported source kind"}`))
	if got.Code != CodeTransient || !got.Retryable() || !strings.Contains(got.Hint, "further retries will not help") {
		t.Fatalf("500: code %v retryable %t hint %q", got.Code, got.Retryable(), got.Hint)
	}

	if other := FromHTTP(503, nil); strings.Contains(other.Hint, "further retries") {
		t.Fatalf("503 hint changed: %q", other.Hint)
	}
}

// The management API answers 400 when MongoDB is down: that is a server
// outage (exit 9, retryable), not an invalid request; any other 400 stays
// exit 7.
func TestFromHTTPDatastoreOutageIsTransient(t *testing.T) {
	for _, msg := range []string{
		`Timed out after 30000 ms while waiting to connect. Client view of cluster state is {type=UNKNOWN, servers=[{address=mongodb:27017, type=UNKNOWN, state=CONNECTING, exception={com.mongodb.MongoSocketOpenException: Exception opening socket}}]`,
		`com.mongodb.MongoTimeoutException: Timed out after 30000 ms while waiting for a server that matches WritableServerSelector`,
		`An error occurs while trying to create api: Mongo connection refused`,
		`org.springframework.dao.DataAccessResourceFailureException: Timed out`,
	} {
		body, _ := json.Marshal(map[string]any{"message": msg, "http_status": 400})

		ce := FromHTTP(400, body)
		if ce.Code != CodeTransient || !ce.Retryable() || ce.HTTPStatus != 400 {
			t.Errorf("%q: code %v retryable %v", msg, ce.Code, ce.Retryable())
		}
	}

	if ce := FromHTTP(400, []byte(`{"message":"Name is required","http_status":400}`)); ce.Code != CodeInvalid {
		t.Errorf("a plain 400: code %v", ce.Code)
	}

	if ce := FromHTTP(400, []byte(`{"message":"field mongoUri timeout must be positive","http_status":400}`)); ce.Code != CodeInvalid {
		t.Errorf("a validation message naming mongo and a timeout: code %v", ce.Code)
	}
}
