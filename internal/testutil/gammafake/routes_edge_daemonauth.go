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

package gammafake

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"io"
	"math/big"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"
)

// Edge daemon authentication (owner: wp1-discovery), stateful per fake. The
// rules are those of the edge 3.0.1 module (DaemonAuthentication and
// FleetCertificateRefusedException class files, spikes.md WP1-R2S2): the
// thumbprint is base64url (no padding) of the SHA-256 of the DER; a CA, a PEM
// that does not parse and a thumbprint already enrolled are refused with 400
// and technicalCode edge.fleetCertificate.{ca,invalid,empty,alreadyUsed}
// (also on _validate); at least one method stays on, mTLS on and keyless off
// need an active certificate, and the last active certificate cannot be
// removed while mTLS is on (edge.fleetCertificate.remove.last). The GET
// starts from the recorded fixture (keyless on, mTLS off, no certificate).
// The write answer bodies are synthetic (never observed live: the
// singletons are not written on the shared stack, 07 P1b-8).
func init() {
	register("edge-daemon-auth", func(s *Server) {
		const auth = "/gamma/organizations/{org}/environments/{env}/modules/edge/daemon-authentication"

		st := newDaemonAuthState()

		s.Handle(http.MethodGet, auth, func(*http.Request) Response { return st.document() })
		s.Handle(http.MethodPost, auth+"/certificate/_validate", st.inspect)
		s.Handle(http.MethodPut, auth+"/certificate", st.enrol)
		s.Handle(http.MethodDelete, auth+"/certificate/{id}", st.remove)
		s.Handle(http.MethodPut, auth+"/methods", st.setMethods)
	})
}

type daemonCert struct {
	ID         string `json:"id"`
	Name       string `json:"name,omitempty"`
	Thumbprint string `json:"thumbprint"`
	Subject    string `json:"subject"`
	Issuer     string `json:"issuer"`
	NotAfter   string `json:"notAfter"`
	StartsAt   string `json:"startsAt,omitempty"`
	EndsAt     string `json:"endsAt,omitempty"`
	Status     string `json:"status"`
}

type daemonMethods struct {
	MTLS    bool `json:"mtls"`
	Keyless bool `json:"keyless"`
}

type daemonAuthState struct {
	mu      sync.Mutex
	certs   []daemonCert
	methods daemonMethods
	next    int
}

func newDaemonAuthState() *daemonAuthState {
	st := &daemonAuthState{methods: daemonMethods{Keyless: true}}

	if resp, err := LoadFixture("edge.daemon-auth"); err == nil {
		var doc struct {
			Methods daemonMethods `json:"methods"`
		}

		if json.Unmarshal(resp.Body, &doc) == nil {
			st.methods = doc.Methods
		}
	}

	return st
}

func (st *daemonAuthState) document() Response {
	st.mu.Lock()
	defer st.mu.Unlock()

	return st.documentLocked()
}

func (st *daemonAuthState) documentLocked() Response {
	certs := append([]daemonCert{}, st.certs...)
	b, _ := json.Marshal(map[string]any{"configured": true, "certificates": certs, "methods": st.methods})

	return Response{Status: http.StatusOK, Body: b}
}

func edgeError(status int, code, msg string) Response {
	body := map[string]any{"message": msg, "http_status": status}
	if code != "" {
		body["technicalCode"] = code
	}

	b, _ := json.Marshal(body)

	return Response{Status: status, Body: b}
}

func certRefused(kind, msg string) Response {
	return edgeError(http.StatusBadRequest, "edge.fleetCertificate."+kind, msg)
}

// readCert reads {certificate} and returns the certificate entry the module
// would build, or the 400 it would answer.
func (st *daemonAuthState) readCert(r *http.Request) (daemonCert, *Response) {
	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

	var body struct {
		Certificate string `json:"certificate"`
		Name        string `json:"name"`
		StartsAt    string `json:"startsAt"`
		EndsAt      string `json:"endsAt"`
	}

	if json.Unmarshal(data, &body) != nil || strings.TrimSpace(body.Certificate) == "" {
		resp := edgeError(http.StatusBadRequest, "", "certificate must not be blank")

		return daemonCert{}, &resp
	}

	block, _ := pem.Decode([]byte(body.Certificate))
	if block == nil || block.Type != "CERTIFICATE" {
		resp := certRefused("empty", "The PEM contains no certificate.")

		return daemonCert{}, &resp
	}

	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		resp := certRefused("invalid", "The certificate does not parse as a PEM X.509 certificate.")

		return daemonCert{}, &resp
	}

	if cert.IsCA {
		resp := certRefused("ca", "The certificate is a certificate authority: enrol the leaf a daemon presents.")

		return daemonCert{}, &resp
	}

	sum := sha256.Sum256(block.Bytes)
	c := daemonCert{
		Name: body.Name, Thumbprint: base64.RawURLEncoding.EncodeToString(sum[:]),
		Subject: cert.Subject.String(), Issuer: cert.Issuer.String(),
		NotAfter: cert.NotAfter.UTC().Format(time.RFC3339), StartsAt: body.StartsAt, EndsAt: body.EndsAt, Status: "ACTIVE",
	}

	for _, have := range st.certs {
		if have.Thumbprint == c.Thumbprint {
			resp := certRefused("alreadyUsed", "A certificate with thumbprint "+c.Thumbprint+" is already enrolled in this environment.")

			return daemonCert{}, &resp
		}
	}

	return c, nil
}

func (st *daemonAuthState) inspect(r *http.Request) Response {
	st.mu.Lock()
	defer st.mu.Unlock()

	c, refused := st.readCert(r)
	if refused != nil {
		return *refused
	}

	b, _ := json.Marshal(map[string]string{"thumbprint": c.Thumbprint, "subject": c.Subject, "issuer": c.Issuer, "notAfter": c.NotAfter})

	return Response{Status: http.StatusOK, Body: b}
}

func (st *daemonAuthState) enrol(r *http.Request) Response {
	st.mu.Lock()
	defer st.mu.Unlock()

	c, refused := st.readCert(r)
	if refused != nil {
		return *refused
	}

	st.next++
	c.ID = "fleet-cert-" + strconv.Itoa(st.next)
	st.certs = append(st.certs, c)

	return st.documentLocked()
}

func (st *daemonAuthState) remove(r *http.Request) Response {
	st.mu.Lock()
	defer st.mu.Unlock()

	id := r.URL.Path[strings.LastIndex(r.URL.Path, "/")+1:]

	for i, c := range st.certs {
		if c.ID != id {
			continue
		}

		if st.methods.MTLS && len(st.certs) == 1 {
			return certRefused("remove.last", "This is the last active certificate of the fleet while mTLS is on: "+
				"enrol its replacement first, or turn mTLS off.")
		}

		st.certs = append(st.certs[:i], st.certs[i+1:]...)

		return Response{Status: http.StatusNoContent}
	}

	return edgeError(http.StatusNotFound, "", "No fleet certificate "+id+" is enrolled in this environment.")
}

func (st *daemonAuthState) setMethods(r *http.Request) Response {
	st.mu.Lock()
	defer st.mu.Unlock()

	data, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))

	var want daemonMethods
	if json.Unmarshal(data, &want) != nil {
		return edgeError(http.StatusBadRequest, "", "the body is not an AuthenticationMethodsRequest")
	}

	switch {
	case !want.MTLS && !want.Keyless:
		return edgeError(http.StatusBadRequest, "", "At least one authentication method must stay on.")
	case want.MTLS && len(st.certs) == 0:
		return edgeError(http.StatusBadRequest, "", "mTLS cannot be turned on while the fleet carries no active certificate.")
	case !want.Keyless && len(st.certs) == 0:
		return edgeError(http.StatusBadRequest, "", "Keyless cannot be turned off yet: the fleet carries no active certificate.")
	}

	st.methods = want

	return st.documentLocked()
}

// FleetCertificatePEM returns a fresh self-signed certificate (a clientAuth
// leaf, or a CA when isCA) as PEM, for tests of the daemon certificate
// leaves. The private key is discarded.
func FleetCertificatePEM(t testing.TB, cn string, isCA bool) string {
	t.Helper()

	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}

	tmpl := &x509.Certificate{
		SerialNumber: big.NewInt(time.Now().UnixNano()), Subject: pkix.Name{CommonName: cn},
		NotBefore: time.Now().Add(-time.Minute), NotAfter: time.Now().Add(48 * time.Hour),
		ExtKeyUsage: []x509.ExtKeyUsage{x509.ExtKeyUsageClientAuth}, BasicConstraintsValid: true, IsCA: isCA,
	}

	der, err := x509.CreateCertificate(rand.Reader, tmpl, tmpl, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}

	return string(pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der}))
}
