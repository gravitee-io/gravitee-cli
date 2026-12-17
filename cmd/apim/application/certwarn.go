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

package application

import (
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"fmt"
	"strings"
	"time"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// mtlsHelp is shared by the application commands that send or show the
// client certificates an MTLS plan matches.
const mtlsHelp = `

Client certificates (MTLS plans): settings.tls.client_certificates (or the
older settings.tls.client_certificate) hold PEM certificates. An MTLS plan
matches the certificate the client presents with one registered on a
subscribed application. APIM does not refuse an expired certificate, at
registration or at expiry, and the gateway checks the chain and the validity
dates only when its TLS listener has a truststore with clientAuth configured
(gravitee.yml or its environment variables, which gctl does not configure).
gctl warns on stderr when a certificate it sends or reads is expired or not
yet valid.`

// now is replaced by tests.
var now = time.Now

// warnCertValidity warns on stderr for every client certificate in doc (an
// application body or the server's answer) that is expired or not yet
// valid. A value that does not parse is left to the server.
func warnCertValidity(f *factory.Factory, doc []byte) {
	var app struct {
		Settings struct {
			TLS struct {
				One   string `json:"client_certificate"`
				Many  []cert `json:"client_certificates"`
				Camel []cert `json:"clientCertificates"`
			} `json:"tls"`
		} `json:"settings"`
	}

	if json.Unmarshal(doc, &app) != nil {
		return
	}

	tls := app.Settings.TLS
	pems := []string{tls.One}

	for _, c := range append(tls.Many, tls.Camel...) {
		pems = append(pems, c.Certificate)
	}

	t := now()

	for _, p := range pems {
		for _, c := range parseCerts(p) {
			if msg := validityProblem(c, t); msg != "" {
				aicmd.NewPrinter(f).Warn("%s", msg)
			}
		}
	}
}

type cert struct {
	Certificate string `json:"certificate"`
}

// parseCerts reads the certificates of a PEM text, or of base64-encoded PEM.
func parseCerts(s string) []*x509.Certificate {
	s = strings.TrimSpace(s)
	if s == "" {
		return nil
	}

	if !strings.Contains(s, "-----BEGIN") {
		dec, err := base64.StdEncoding.DecodeString(s)
		if err != nil {
			return nil
		}

		s = string(dec)
	}

	var out []*x509.Certificate

	rest := []byte(s)

	for {
		var block *pem.Block

		block, rest = pem.Decode(rest)
		if block == nil {
			return out
		}

		if c, err := x509.ParseCertificate(block.Bytes); err == nil {
			out = append(out, c)
		}
	}
}

func validityProblem(c *x509.Certificate, t time.Time) string {
	subject := aicmd.Cell(c.Subject.String())

	switch {
	case t.After(c.NotAfter):
		return fmt.Sprintf("the client certificate %q expired on %s; an MTLS plan still accepts it unless the gateway "+
			"listener checks validity with a truststore (see 'gctl apim app update --help')", subject, c.NotAfter.UTC().Format(time.RFC3339))
	case t.Before(c.NotBefore):
		return fmt.Sprintf("the client certificate %q is not valid before %s; an MTLS plan accepts it already unless the "+
			"gateway listener checks validity with a truststore (see 'gctl apim app update --help')", subject, c.NotBefore.UTC().Format(time.RFC3339))
	}

	return ""
}
