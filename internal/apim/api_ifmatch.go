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

package apim

import (
	"encoding/json"
	"fmt"

	"gravitee.io/gctl/internal/client"
)

// APIConditionalService reads an API with its entity tag and updates it only
// if it was not changed since (If-Match), so a read-modify-write cannot
// silently overwrite a concurrent edit. The management v2 API sends the tag
// with GET .../apis/{api} and answers 412 to a PUT whose If-Match is stale.
type APIConditionalService interface {
	// GetAPIWithETag returns the API and its entity tag ("" when the server
	// or the client gives none).
	GetAPIWithETag(apiID string) (json.RawMessage, string, error)
	// UpdateAPIIfMatch PUTs the API with If-Match: etag. An empty etag sends
	// a plain PUT, like UpdateAPI.
	UpdateAPIIfMatch(apiID string, body json.RawMessage, etag string) (json.RawMessage, error)
}

// GetAPIWithETag calls GET /management/v2/environments/{env}/apis/{api}.
func (s *service) GetAPIWithETag(apiID string) (json.RawMessage, string, error) {
	path := s.v2(fmt.Sprintf("apis/%s", apiID))

	eg, ok := s.client.(client.ETagGetter)
	if !ok {
		data, err := s.client.Get(path)
		if err != nil {
			return nil, "", err
		}

		return raw(data), "", nil
	}

	data, etag, err := eg.GetWithETag(path)
	if err != nil {
		return nil, "", err
	}

	return raw(data), etag, nil
}

// UpdateAPIIfMatch calls PUT /management/v2/environments/{env}/apis/{api}
// with If-Match. A client without If-Match support is refused rather than
// sent an unconditional PUT.
func (s *service) UpdateAPIIfMatch(apiID string, body json.RawMessage, etag string) (json.RawMessage, error) {
	if etag == "" {
		return s.UpdateAPI(apiID, body)
	}

	im, ok := s.client.(client.IfMatchClient)
	if !ok {
		return nil, fmt.Errorf("API update failed: this client cannot send a conditional update (If-Match)")
	}

	data, err := im.PutIfMatch(s.v2(fmt.Sprintf("apis/%s", apiID)), body, etag)
	if err != nil {
		return nil, fmt.Errorf("API update failed: %w", err)
	}

	return raw(data), nil
}
