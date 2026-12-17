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

package gamma

import (
	"bytes"
	"encoding/json"
	"net/url"

	"gravitee.io/gctl/internal/redact"
)

// CredentialStrategies are the strategies the server accepts (SB-CRED-1).
var CredentialStrategies = []string{"API_KEY", "BASIC", "BEARER", "OAUTH2", "SERVICE_ACCOUNT"}

// CredentialService covers the Gamma core credential vault
// ({GAMMA}/credentials). Owned by wp1-discovery. Every response has its
// secretReferences masked whole (07 §5.1): a reference names where the
// secret is stored, which an agent never needs.
type CredentialService interface {
	// CredentialList is GET {GAMMA}/credentials ({data,pagination}, 1-based).
	CredentialList(opts ListOpts) (Page, error)
	// CredentialGet is GET {GAMMA}/credentials/{id}.
	CredentialGet(id string) ([]byte, error)
	// CredentialConsumers is GET {GAMMA}/credentials/{id}/consumers.
	CredentialConsumers(id string) ([]byte, error)
	// CredentialCreate is POST {GAMMA}/credentials
	// {name,strategy,configuration,values}.
	CredentialCreate(body any) ([]byte, error)
	// CredentialUpdate is PUT {GAMMA}/credentials/{id} {name,configuration}
	// (strategy is refused by the server; values are kept when omitted).
	CredentialUpdate(id string, body any) ([]byte, error)
	// CredentialRotate is POST {GAMMA}/credentials/{id}/_rotate {values}.
	CredentialRotate(id string, body any) ([]byte, error)
	// CredentialDelete is DELETE {GAMMA}/credentials/{id}.
	CredentialDelete(id string) error
}

// CredentialList implements CredentialService.
func (s *service) CredentialList(opts ListOpts) (Page, error) {
	page, err := s.list(s.gamma().Lit("credentials"), AIMPage{}, opts, url.Values{})
	if err != nil {
		return Page{}, err
	}

	for i, raw := range page.Items {
		if page.Items[i], err = MaskSecretReferences(raw); err != nil {
			return Page{}, err
		}
	}

	return page, nil
}

// CredentialGet implements CredentialService.
func (s *service) CredentialGet(id string) ([]byte, error) {
	return maskRefs(s.get(s.gamma().Lit("credentials").ID(id).Build()))
}

// CredentialConsumers implements CredentialService.
func (s *service) CredentialConsumers(id string) ([]byte, error) {
	return s.get(s.gamma().Lit("credentials").ID(id).Lit("consumers").Build())
}

// CredentialCreate implements CredentialService.
func (s *service) CredentialCreate(body any) ([]byte, error) {
	path, err := s.gamma().Lit("credentials").Build()

	return maskRefs(s.post(path, err, body))
}

// CredentialUpdate implements CredentialService.
func (s *service) CredentialUpdate(id string, body any) ([]byte, error) {
	path, err := s.gamma().Lit("credentials").ID(id).Build()

	return maskRefs(s.w1Put(path, err, body))
}

// CredentialRotate implements CredentialService.
func (s *service) CredentialRotate(id string, body any) ([]byte, error) {
	path, err := s.gamma().Lit("credentials").ID(id).Lit("_rotate").Build()

	return maskRefs(s.post(path, err, body))
}

// CredentialDelete implements CredentialService.
func (s *service) CredentialDelete(id string) error {
	return s.w1Delete(s.gamma().Lit("credentials").ID(id).Build())
}

func maskRefs(data []byte, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	return MaskSecretReferences(data)
}

// credentialSecretKeys are masked whole in every credential response:
// secretReferences (where a secret is stored) and values (the request key
// of the secrets, never expected in a response; masked in case it is).
var credentialSecretKeys = map[string]bool{"secretReferences": true, "values": true}

// MaskSecretReferences masks every string below a "secretReferences" or
// "values" key, at any depth, and keeps booleans (managed). A body that is not JSON (or is
// empty) is returned unchanged: it was already free-text redacted.
func MaskSecretReferences(data []byte) ([]byte, error) {
	trimmed := bytes.TrimSpace(data)
	if len(trimmed) == 0 {
		return data, nil
	}

	dec := json.NewDecoder(bytes.NewReader(trimmed))
	dec.UseNumber()

	var v any
	if dec.Decode(&v) != nil {
		return data, nil
	}

	return redact.Marshal(maskUnder(v, false))
}

func maskUnder(v any, masking bool) any {
	switch n := v.(type) {
	case map[string]any:
		out := make(map[string]any, len(n))
		for k, c := range n {
			out[k] = maskUnder(c, masking || credentialSecretKeys[k])
		}

		return out
	case []any:
		out := make([]any, len(n))
		for i, c := range n {
			out[i] = maskUnder(c, masking)
		}

		return out
	case string:
		if masking && n != "" {
			return redact.Mask
		}

		return n
	default:
		return n
	}
}
