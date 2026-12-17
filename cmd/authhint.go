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

package cmd

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"strings"
	"time"

	"gravitee.io/gctl/internal/authstate"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

// authRefused reports a server 401: the context's token is missing,
// expired or revoked (not a local "no context" refusal).
func authRefused(err error) bool {
	ce := clierr.Classify(err)

	return ce != nil && ce.Code == clierr.CodeAuth && ce.HTTPStatus == 401
}

// authHint names the context and URL the server refused and the exact login
// command that fixes it (acceptance gap F-C1). It never names the token.
func authHint(f *factory.Factory) string {
	r := f.Resolved
	if r == nil {
		return ""
	}

	product := f.Product
	if product == "" {
		product = r.Type
	}

	if product != "am" {
		product = "apim"
	}

	if r.Name == "env" {
		return fmt.Sprintf("the server at %s refused the token in GCTL_%s_TOKEN (missing, expired or revoked): "+
			"set a valid token, or unset GCTL_%s_URL and GCTL_%s_TOKEN to use a context",
			r.URL, strings.ToUpper(product), strings.ToUpper(product), strings.ToUpper(product))
	}

	return fmt.Sprintf("context %q (%s) was refused: its token is missing, expired or revoked. Log in again: "+
		"gctl login %s --url %s --token-stdin --context %s < token.txt", r.Name, r.URL, product, r.URL, r.Name)
}

// noteAuthOutcome records a 401 of a configured context, so `gctl context
// list` marks it, and forgets it after a call of that context succeeds.
// Errors writing the state file are ignored: it is a convenience.
func noteAuthOutcome(f *factory.Factory, err error) {
	r := f.Resolved
	if r == nil || r.Name == "" || r.Name == "env" || f.ReadOnly {
		return
	}

	if err == nil {
		_ = authstate.Clear(f.ConfigPath, r.Name)

		return
	}

	if authRefused(err) {
		product := f.Product
		if product == "" {
			product = r.Type
		}

		_ = authstate.Mark(f.ConfigPath, r.Name, product, time.Now())
	}
}

// withAuthHint returns err with the F-C1 hint when the server refused the
// context's token.
func withAuthHint(f *factory.Factory, err error) error {
	if !authRefused(err) {
		return err
	}

	hint := authHint(f)
	if hint == "" {
		return err
	}

	return clierr.Classify(err).WithHint(hint)
}

// prefixHint explains a bare 404 (no JSON body) from a context URL with no
// path: the control plane is likely behind a reverse proxy under a prefix
// that the URL lacks (acceptance gap F-C2, R2-C1). It returns "" otherwise.
func prefixHint(f *factory.Factory, err error) string {
	var apiErr *client.APIError
	if !errors.As(err, &apiErr) || apiErr.Status != 404 || json.Valid(apiErr.Body) || f.Resolved == nil {
		return ""
	}

	u, perr := url.Parse(f.Resolved.URL)
	if perr != nil || strings.Trim(u.Path, "/") != "" {
		return ""
	}

	product := f.Product
	if product == "" {
		product = f.Resolved.Type
	}

	if product != "am" {
		product = "apim"
	}

	return fmt.Sprintf("the server at %s answered 404 with no API error body: if %s is served behind a reverse proxy "+
		"under a path prefix (for example https://host/%s), log in with it: gctl login %s --url https://host/%s "+
		"--token-stdin --context %s < token.txt (--debug shows the full URL tried)",
		cmdutil.DisplayURL(f.Resolved.URL), strings.ToUpper(product), product, product, product, f.Resolved.Name)
}

// withPrefixHint adds prefixHint to a contract error that has no hint.
func withPrefixHint(f *factory.Factory, err error) error {
	hint := prefixHint(f, err)
	if hint == "" {
		return err
	}

	ce := clierr.Classify(err)
	if ce.Hint != "" {
		return err
	}

	return ce.WithHint(hint)
}
