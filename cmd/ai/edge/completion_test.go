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

package edge

import (
	"encoding/json"
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// spikeLeaf is a self-signed clientAuth leaf generated for the live spike
// WP1-R2S2 (private key discarded). The 4.14.3 edge module answered its
// POST …/certificate/_validate with spikeThumbprint.
const (
	spikeLeaf = "-----BEGIN CERTIFICATE-----\n" +
		"MIIBgjCCASigAwIBAgIUGMgwg2eCYwaSq6VS9w97YBRurNEwCgYIKoZIzj0EAwIw\n" +
		"HjEcMBoGA1UEAwwTZHItZTJlLXNwaWtlMDEtbGVhZjAeFw0yNjEyMTUyMjQzNTZa\n" +
		"Fw0yNjEyMTcyMjQzNTZaMB4xHDAaBgNVBAMME2RyLWUyZS1zcGlrZTAxLWxlYWYw\n" +
		"WTATBgcqhkjOPQIBBggqhkjOPQMBBwNCAARkjcffuN1hJSEC/Uhr7NqLjsTF446L\n" +
		"ub+vp6mjjq6Vp3Emo2Sbsf4KHWxfM3zi6dpqDnVFQbG3lRqNobKZzUm4o0QwQjAd\n" +
		"BgNVHQ4EFgQUeM6DePPPiaQ1O5LAd+I+zXwtPAcwDAYDVR0TAQH/BAIwADATBgNV\n" +
		"HSUEDDAKBggrBgEFBQcDAjAKBggqhkjOPQQDAgNIADBFAiAeCCuP/Zf2mxIegHx2\n" +
		"o/DgdC19xGNOpYK6uLGrEv62aQIhANAOsABMcvBZtNwXZfsP2dsCVkFB5Aw0N9yE\n" +
		"khcdG4si\n" +
		"-----END CERTIFICATE-----\n"
	spikeThumbprint = "i4WGM6pkHsxHd2yrmU2YQXw59vPpMsX8m9grZSFPONA"
)

type edgeRead struct {
	args   []string
	routes map[string]string // GET path -> 200 body
	ids    string            // -o id output ("" for an object)
	head   string            // table prefix
}

func edgeReads() map[string]edgeRead {
	return map[string]edgeRead{
		"config validate": {[]string{"config", "validate"}, map[string]string{valPath: passingValidation}, "", "APP"},
		"daemon get":      {[]string{"daemon", "get"}, map[string]string{kit.Edge + "/daemon": `{"version":"2.0.0","environmentId":"DEFAULT"}`}, "", ""},
		"daemon-auth get": {[]string{"daemon-auth", "get"}, map[string]string{authPath: keylessOffAuth}, "", ""},
		"platform-urls":   {[]string{"platform-urls"}, map[string]string{kit.Edge + "/platform-urls": `{}`}, "", ""},
		"agent-template":  {[]string{"agent-template", "list"}, map[string]string{kit.Edge + "/agents": templates}, "claude-code\nbare", "ID"},
		"api list": {[]string{"api", "list"}, map[string]string{
			kit.Edge + "/apis": `{"items":[{"id":"a1","name":"one"},{"id":"a2","name":"two"}],"matchingApis":2,"truncated":false}`,
		}, "a1\na2", "ID"},
		"api get": {[]string{"api", "get", "a1"}, map[string]string{kit.Edge + "/apis/a1": apiA1}, "", ""},
		"api subscriptions": {[]string{"api", "subscriptions", "a1", "p1"}, map[string]string{
			kit.Edge + "/apis/a1": apiA1,
			subsPath:              `[{"subscriptionId":"s1","applicationId":"app1","applicationName":"one"}]`,
		}, "s1", "SUBSCRIPTION ID"},
	}
}

func normalise(v any) any {
	b, _ := json.Marshal(v)

	var out any
	_ = json.Unmarshal(b, &out)

	return out
}

// Output class (05 §4.2) over the edge reads: json and yaml carry equal
// data, -o id prints only the ids of a list, a list table has its header.
func TestEdgeReadsOutputFormats(t *testing.T) {
	for name, rc := range edgeReads() {
		run := func(format string) string {
			srv := kit.NewServer()
			for path, body := range rc.routes {
				srv.On("GET", path, kit.OK(body))
			}

			e, root := newEnv(srv)
			e.F.OutputFormat = format

			if code := e.Run(t, root(), rc.args...); code != 0 {
				t.Fatalf("%s -o %s: exit %d: %s", name, format, code, e.Err.String())
			}

			if len(e.Mutating()) != 0 {
				t.Fatalf("%s: a read sent %v", name, e.Mutating())
			}

			return e.Out.String()
		}

		var fromJSON, fromYAML any
		if err := json.Unmarshal([]byte(run("json")), &fromJSON); err != nil {
			t.Fatalf("%s: json: %v", name, err)
		}

		if err := yaml.Unmarshal([]byte(run("yaml")), &fromYAML); err != nil {
			t.Fatalf("%s: yaml: %v", name, err)
		}

		if !reflect.DeepEqual(normalise(fromJSON), normalise(fromYAML)) {
			t.Errorf("%s: json and yaml differ:\n%v\n%v", name, fromJSON, fromYAML)
		}

		if rc.ids != "" {
			if got := strings.TrimSpace(run("id")); got != rc.ids {
				t.Errorf("%s: -o id = %q, want %q", name, got, rc.ids)
			}
		}

		if got := run("table"); rc.head != "" && !strings.HasPrefix(got, rc.head) {
			t.Errorf("%s: table = %q", name, got)
		}
	}
}

// Errors class: a 401, 403 or 500 on the first call of each assigned edge
// leaf is exit 3, 4 or 9 with the JSON error envelope, and nothing mutating
// is sent after it.
func TestEdgeLeavesKeepServerErrorCodes(t *testing.T) {
	cert := writeFile(t, spikeLeaf)
	leaves := map[string]struct {
		args          []string
		method, route string
	}{
		"config validate":   {[]string{"config", "validate"}, "GET", valPath},
		"config validate f": {[]string{"config", "validate", "-f", writeFile(t, currentCfg)}, "POST", draftPath},
		"daemon get":        {[]string{"daemon", "get"}, "GET", kit.Edge + "/daemon"},
		"daemon-auth get":   {[]string{"daemon-auth", "get"}, "GET", authPath},
		"set-methods":       {[]string{"daemon-auth", "set-methods", "--keyless", "off", "--dry-run"}, "GET", authPath},
		"cert inspect":      {[]string{"daemon-auth", "cert", "inspect", "-f", cert}, "POST", authPath + "/certificate/_validate"},
		"cert enrol":        {[]string{"daemon-auth", "cert", "enrol", "-f", cert, "--dry-run"}, "GET", authPath},
		"cert remove":       {[]string{"daemon-auth", "cert", "remove", "c1", "--dry-run"}, "GET", authPath},
		"platform-urls":     {[]string{"platform-urls"}, "GET", kit.Edge + "/platform-urls"},
		"agent-template":    {[]string{"agent-template", "list"}, "GET", kit.Edge + "/agents"},
		"api list":          {[]string{"api", "list"}, "GET", kit.Edge + "/apis"},
		"api get":           {[]string{"api", "get", "a1"}, "GET", kit.Edge + "/apis/a1"},
		"api subscriptions": {[]string{"api", "subscriptions", "a1", "p1"}, "GET", kit.Edge + "/apis/a1"},
	}

	for name, l := range leaves {
		for status, want := range map[int]int{401: 3, 403: 4, 500: 9} {
			e, root := newEnv(kit.NewServer().On(l.method, l.route, kit.Status(status, `{"message":"synthetic"}`)))

			if code := e.Run(t, root(), l.args...); code != want {
				t.Errorf("%s / %d: exit %d, want %d", name, status, code, want)

				continue
			}

			if env := e.ErrorEnvelope(t); env["code"] == nil {
				t.Errorf("%s / %d: no error envelope", name, status)
			}

			if l.method == "GET" && len(e.Mutating()) != 0 {
				t.Errorf("%s / %d: calls %v", name, status, e.Calls())
			}
		}
	}
}

// Refusal class: an extra argument, a malformed id or a missing flag exits 2
// before any request.
func TestEdgeLeavesRefuseBadInputWithoutACall(t *testing.T) {
	for _, args := range [][]string{
		{"config", "validate", "extra"},
		{"daemon", "get", "extra"},
		{"daemon-auth", "get", "extra"},
		{"platform-urls", "extra"},
		{"agent-template", "list", "extra"},
		{"api", "list", "extra"},
		{"api", "get"},
		{"api", "get", "a/b"},
		{"api", "subscriptions", "a1"},
		{"daemon-auth", "set-methods"},
		{"daemon-auth", "set-methods", "--mtls", "maybe"},
		{"daemon-auth", "cert", "inspect"},
		{"daemon-auth", "cert", "enrol", "-f", writeFile(t, "not a pem")},
		{"daemon-auth", "cert", "remove"},
		{"daemon-auth", "cert", "remove", "a/b"},
	} {
		e, root := newEnv(kit.NewServer())
		if code := e.Run(t, root(), args...); code != 2 || len(e.Calls()) != 0 {
			t.Errorf("%v: exit %d calls %v", args, code, e.Calls())
		}
	}
}

// The thumbprint gctl computes from a PEM is the edge module's: base64url
// (no padding) SHA-256 of the DER, as the live module answered for this leaf
// (spikes.md WP1-R2S2). A PEM that does not decode has none.
func TestPEMThumbprintIsTheModulesThumbprint(t *testing.T) {
	if got := pemThumbprint(spikeLeaf); got != spikeThumbprint {
		t.Fatalf("thumbprint = %q, want %q", got, spikeThumbprint)
	}

	for _, bad := range []string{"", "no pem", "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----\n"} {
		if got := pemThumbprint(bad); got != "" {
			t.Errorf("%q: thumbprint %q, want none", bad, got)
		}
	}
}

func enrolledAuth(id, thumb string) string {
	return `{"configured":true,"certificates":[{"id":"` + id + `","thumbprint":"` + thumb +
		`","status":"ACTIVE"}],"methods":{"mtls":true,"keyless":false}}`
}

// Idempotent re-run: a certificate whose thumbprint is already listed is
// "unchanged": no _validate (the module would refuse it with
// edge.fleetCertificate.alreadyUsed), no PUT, no token needed; the dry run
// plans zero items.
func TestCertEnrolOfAnEnrolledCertificateIsUnchanged(t *testing.T) {
	file := writeFile(t, spikeLeaf)
	listed := enrolledAuth("fc-1", spikeThumbprint)

	e, root := newEnv(kit.NewServer().On("GET", authPath, kit.OK(listed)))
	if code := e.Run(t, root(), "daemon-auth", "cert", "enrol", "-f", file); code != 0 {
		t.Fatalf("exit %d: %s", code, e.Err.String())
	}

	out := e.JSON(t)
	if out["status"] != "unchanged" || out["id"] != spikeThumbprint || out["certificateId"] != "fc-1" {
		t.Fatalf("output = %v", out)
	}

	if got := strings.Join(e.Calls(), ","); got != "GET "+authPath {
		t.Fatalf("calls = %s", got)
	}

	e2, root2 := newEnv(kit.NewServer().On("GET", authPath, kit.OK(listed)))
	if code := e2.Run(t, root2(), "daemon-auth", "cert", "enrol", "-f", file, "--dry-run"); code != 0 {
		t.Fatalf("dry run: exit %d", code)
	}

	var plan struct {
		Items []any    `json:"items"`
		Notes []string `json:"notes"`
	}

	if err := json.Unmarshal(e2.Out.Bytes(), &plan); err != nil || len(plan.Items) != 0 || len(e2.Mutating()) != 0 {
		t.Fatalf("dry run plan = %s calls %v", e2.Out.String(), e2.Calls())
	}
}

// Read-back: the enrolled certificate is found by the thumbprint the module
// returned, and its id is reported; a list holding another certificate only
// is exit 6 (the count alone no longer passes).
func TestCertEnrolReadsBackByThumbprint(t *testing.T) {
	file := writeFile(t, spikeLeaf)
	srv := func(after string) *kit.Server {
		return kit.NewServer().
			On("GET", authPath, kit.OK(keylessOnAuth), kit.OK(after)).
			On("POST", authPath+"/certificate/_validate", kit.OK(`{"thumbprint":"`+spikeThumbprint+`"}`)).
			On("PUT", authPath+"/certificate", kit.OK("{}"))
	}

	e, root := newEnv(srv(enrolledAuth("fc-1", spikeThumbprint)))
	tok := e.ConfirmToken(t, root, "daemon-auth", "cert", "enrol", "-f", file)

	e2, root2 := newEnv(srv(enrolledAuth("fc-1", spikeThumbprint)))
	if code := e2.Run(t, root2(), "daemon-auth", "cert", "enrol", "-f", file, "--confirm", tok); code != 0 {
		t.Fatalf("exit %d: %s", code, e2.Err.String())
	}

	if out := e2.JSON(t); out["status"] != "enrolled" || out["certificateId"] != "fc-1" || out["certificates"] != float64(1) {
		t.Fatalf("output = %v", out)
	}

	e3, root3 := newEnv(srv(enrolledAuth("fc-9", "another")))
	if code := e3.Run(t, root3(), "daemon-auth", "cert", "enrol", "-f", file, "--confirm", tok); code != 6 {
		t.Fatalf("another certificate listed: exit %d, want 6", code)
	}
}

// cert remove takes the certificate id (the {certificateId} path parameter),
// never its thumbprint: a thumbprint is not listed as an id, exit 5, nothing
// sent.
func TestCertRemoveMatchesTheIDOnly(t *testing.T) {
	e, root := newEnv(kit.NewServer().On("GET", authPath, kit.OK(enrolledAuth("fc-1", spikeThumbprint))))

	if code := e.Run(t, root(), "daemon-auth", "cert", "remove", spikeThumbprint, "--dry-run"); code != 5 || len(e.Mutating()) != 0 {
		t.Fatalf("thumbprint as id: exit %d calls %v", code, e.Calls())
	}
}

// When the module's inspect answer carries no thumbprint, the read-back
// needs one more listed certificate than before.
func TestCertEnrolWithoutAThumbprintReadsBackByCount(t *testing.T) {
	file := writeFile(t, spikeLeaf)
	srv := func(after string) *kit.Server {
		return kit.NewServer().
			On("GET", authPath, kit.OK(keylessOnAuth), kit.OK(after)).
			On("POST", authPath+"/certificate/_validate", kit.OK(`{"subject":"CN=x"}`)).
			On("PUT", authPath+"/certificate", kit.OK("{}"))
	}

	e, root := newEnv(srv(keylessOnAuth))
	tok := e.ConfirmToken(t, root, "daemon-auth", "cert", "enrol", "-f", file)

	e2, root2 := newEnv(srv(keylessOnAuth))
	if code := e2.Run(t, root2(), "daemon-auth", "cert", "enrol", "-f", file, "--confirm", tok); code != 6 {
		t.Fatalf("nothing new listed: exit %d, want 6", code)
	}

	e3, root3 := newEnv(srv(enrolledAuth("fc-2", "other")))
	if code := e3.Run(t, root3(), "daemon-auth", "cert", "enrol", "-f", file, "--confirm", tok); code != 0 {
		t.Fatalf("one more listed: exit %d: %s", code, e3.Err.String())
	}
}
