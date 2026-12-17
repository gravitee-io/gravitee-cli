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
	"slices"
	"strings"
	"testing"

	kit "gravitee.io/gctl/internal/aileaf/aileaftest"
)

// O-9: the PUT bodies of the edge singletons follow the request DTOs of the
// edge 3.0.1 module (JAX-RS resource and DTO classes of the jar on the 4.14.3
// stack; the server ignores unknown keys, so a wrong key would be a silent
// no-op). These singletons are never written live (07 P1b-8): this test
// and the nonpersist _validate calls are their shape evidence.
var edgeDTOs = map[string]struct {
	allowed, required []string
}{
	// EdgeConfigurationResource.save(EdgeConfigurationRequest)
	"PUT " + cfgPath: {[]string{"gatewayUrl", "reactorUrl", "proxy", "shadowAi"}, []string{"proxy", "shadowAi"}},
	// saveProxy(EdgeConfigurationRequest$ProxyRequest)
	"PUT " + cfgPath + "/proxy": {[]string{"apps", "dnsDomains", "routes"}, nil},
	// saveShadowAi(EdgeConfigurationRequest$ShadowAiRequest)
	"PUT " + cfgPath + "/shadow-ai": {[]string{"domains", "reportInterval"}, []string{"domains", "reportInterval"}},
	// saveUrls(EdgeConfigurationRequest$UrlsRequest)
	"PUT " + cfgPath + "/urls": {[]string{"gatewayUrl", "reactorUrl", "signInCallbackPort"}, nil},
	// DaemonAuthenticationResource.setMethods(AuthenticationMethodsRequest)
	"PUT " + authPath + "/methods": {[]string{"mtls", "keyless"}, []string{"mtls", "keyless"}},
	// enrolCertificate(EnrolFleetCertificateRequest)
	"PUT " + authPath + "/certificate": {[]string{"certificate", "name", "startsAt", "endsAt"}, []string{"certificate"}},
}

// assertDTOShape checks every PUT body sent to path against its DTO.
func assertDTOShape(t *testing.T, srv *kit.Server, path string) {
	t.Helper()

	const method = "PUT"

	dto, ok := edgeDTOs[method+" "+path]
	if !ok {
		t.Fatalf("no DTO for %s %s", method, path)
	}

	bodies := srv.Bodies(method, path)
	if len(bodies) == 0 {
		t.Fatalf("no %s %s was sent", method, path)
	}

	for _, b := range bodies {
		raw, _ := json.Marshal(b)

		var m map[string]any
		if err := json.Unmarshal(raw, &m); err != nil {
			t.Fatalf("%s %s body is not an object: %s", method, path, raw)
		}

		for k := range m {
			if !slices.Contains(dto.allowed, k) {
				t.Errorf("%s %s sends %q, which the DTO does not read", method, path, k)
			}
		}

		for _, k := range dto.required {
			if m[k] == nil {
				t.Errorf("%s %s misses the required %q", method, path, k)
			}
		}
	}
}

func applyConfirmed(t *testing.T, mk func() *kit.Server, args ...string) (*kit.Env, *kit.Server) {
	t.Helper()

	e, root := newEnv(mk())
	tok := e.ConfirmToken(t, root, args...)

	srv := mk()
	e2, root2 := newEnv(srv)

	if code := e2.Run(t, root2(), append(args, "--confirm", tok)...); code != 0 {
		t.Fatalf("exit = %d: %s", code, e2.Err.String())
	}

	return e2, srv
}

func TestWholeApplyBodyMatchesTheDTO(t *testing.T) {
	_, srv := applyConfirmed(t, func() *kit.Server { return applyServer(changedCfg) },
		"config", "apply", "-f", writeFile(t, changedCfg))

	assertDTOShape(t, srv, cfgPath)
}

func TestSectionApplyBodiesMatchTheDTOs(t *testing.T) {
	_, srv := applyConfirmed(t, shadowServer, "config", "apply", "-f",
		writeFile(t, `{"domains":[{"name":"x.example.com"}],"reportInterval":"PT5M"}`), "--section", "shadow-ai")
	assertDTOShape(t, srv, cfgPath+"/shadow-ai")

	proxyAfter := strings.Replace(currentCfg, "/v1/messages", "/v3", 1)
	proxySrv := func() *kit.Server {
		return kit.NewServer().
			On("GET", cfgPath, kit.OK(currentCfg), kit.OK(proxyAfter)).
			On("POST", draftPath, kit.OK(passingValidation)).
			On("PUT", cfgPath+"/proxy", kit.OK("{}")).
			On("GET", valPath, kit.OK(passingValidation))
	}

	_, srv = applyConfirmed(t, proxySrv, "config", "apply", "-f",
		writeFile(t, `{"apps":[{"name":"a","routes":[{"path":"/v3","apiId":"api1","planId":"p1"}]}],"dnsDomains":[],"routes":[]}`),
		"--section", "proxy")
	assertDTOShape(t, srv, cfgPath+"/proxy")
}

func callbackServer() *kit.Server {
	after := strings.Replace(currentCfg, `"shadowAi"`, `"signInCallbackPort":8765,"shadowAi"`, 1)

	return kit.NewServer().
		On("GET", cfgPath, kit.OK(currentCfg), kit.OK(after)).
		On("PUT", cfgPath+"/urls", kit.OK("{}")).
		On("GET", valPath, kit.OK(passingValidation))
}

func TestURLsSectionSavesTheCallbackPort(t *testing.T) {
	e, srv := applyConfirmed(t, callbackServer, "config", "apply", "-f",
		writeFile(t, `{"signInCallbackPort":8765}`), "--section", "urls")
	assertDTOShape(t, srv, cfgPath+"/urls")

	if out := e.JSON(t); out["status"] != "applied" {
		t.Fatalf("output = %v", out)
	}

	for _, bad := range []string{`{"signInCallbackPort":0}`, `{"signInCallbackPort":70000}`, `{"signInCallbackPort":"80"}`, `{"signInCallbackPort":80.5}`} {
		e, root := newEnv(callbackServer())
		if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, bad), "--section", "urls", "--dry-run"); code != 2 {
			t.Errorf("%s: exit %d, want 2", bad, code)
		}
	}
}

func TestWholeApplyNeverSendsTheCallbackPort(t *testing.T) {
	withPort := strings.Replace(currentCfg, `"shadowAi"`, `"signInCallbackPort":8765,"shadowAi"`, 1)
	changedWithPort := strings.Replace(changedCfg, `"shadowAi"`, `"signInCallbackPort":8765,"shadowAi"`, 1)

	mk := func() *kit.Server {
		return kit.NewServer().
			On("GET", cfgPath, kit.OK(withPort), kit.OK(changedWithPort)).
			On("POST", draftPath, kit.OK(passingValidation)).
			On("PUT", cfgPath, kit.OK("{}")).
			On("GET", valPath, kit.OK(passingValidation))
	}

	// The same port, from a round-tripped GET: dropped from the body.
	_, srv := applyConfirmed(t, mk, "config", "apply", "-f", writeFile(t, changedWithPort))
	assertDTOShape(t, srv, cfgPath)

	// A file without the port keeps it (no false change, no read-back error).
	_, srv = applyConfirmed(t, mk, "config", "apply", "-f", writeFile(t, changedCfg))
	assertDTOShape(t, srv, cfgPath)

	// Another port cannot be saved by the whole PUT: exit 2, nothing sent.
	other := strings.Replace(changedWithPort, "8765", "9999", 1)

	e, root := newEnv(mk())
	if code := e.Run(t, root(), "config", "apply", "-f", writeFile(t, other), "--dry-run"); code != 2 || e.Count("POST", draftPath) != 0 {
		t.Fatalf("exit %d calls %v", code, e.Calls())
	}
}

func TestApplyRefusesKeysTheDTODoesNotRead(t *testing.T) {
	cases := map[string][]string{
		"unknown top-level key":      {"-f", writeFile(t, strings.Replace(changedCfg, `"proxy"`, `"proxies":{},"proxy"`, 1))},
		"no shadowAi":                {"-f", writeFile(t, `{"proxy":{"apps":[],"dnsDomains":[],"routes":[]}}`)},
		"shadow-ai without interval": {"-f", writeFile(t, `{"domains":[]}`), "--section", "shadow-ai"},
		"proxy with a stray key":     {"-f", writeFile(t, `{"apps":[],"tls":true}`), "--section", "proxy"},
		"urls with a stray key":      {"-f", writeFile(t, `{"gatewayUrl":"https://gw.example.com","callbackPort":1}`), "--section", "urls"},
	}

	for name, args := range cases {
		e, root := newEnv(applyServer(changedCfg))
		if code := e.Run(t, root(), append([]string{"config", "apply"}, args...)...); code != 2 {
			t.Errorf("%s: exit %d, want 2 (%s)", name, code, e.Err.String())
		}

		if len(e.Mutating()) != 0 || e.Count("POST", draftPath) != 0 {
			t.Errorf("%s: calls %v", name, e.Calls())
		}
	}
}

func TestDaemonAuthBodiesMatchTheDTOs(t *testing.T) {
	_, srv := applyConfirmed(t, func() *kit.Server { return methodsServer(keylessOffAuth) },
		"daemon-auth", "set-methods", "--keyless", "off")
	assertDTOShape(t, srv, authPath+"/methods")

	enrolled := `{"certificates":[{"id":"c1","thumbprint":"ab12"}],"methods":{"mtls":true,"keyless":false}}`
	_, srv = applyConfirmed(t, func() *kit.Server { return enrolServer(enrolled) },
		"daemon-auth", "cert", "enrol", "-f", writeFile(t, certPEM))
	assertDTOShape(t, srv, authPath+"/certificate")

	// removeCertificate takes only path parameters: no body is sent.
	listed := `{"certificates":[{"id":"c1"}],"methods":{"mtls":true,"keyless":false}}`
	_, srv = applyConfirmed(t, func() *kit.Server { return removeServer(listed, keylessOffAuth) },
		"daemon-auth", "cert", "remove", "c1")

	if b := srv.Bodies("DELETE", authPath+"/certificate/c1"); len(b) != 0 {
		t.Fatalf("remove sent a body: %v", b)
	}
}
