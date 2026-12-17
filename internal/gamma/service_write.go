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
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// Write helpers shared by every area (wp11-platform P0, amendment
// 2026-12-14). Like get and post, each one redacts the response body.

// put performs a PUT and redacts the response.
func (s *service) put(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Put(path, body)
	if err != nil {
		return nil, err
	}

	return redactBody(resp)
}

// putIfMatch performs a conditional PUT (If-Match: etag) and redacts the
// response. A client without If-Match support is an unsupported operation.
func (s *service) putIfMatch(path string, err error, body any, etag string) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	im, ok := s.client.(client.IfMatchClient)
	if !ok {
		return nil, clierr.Unsupported("this client cannot send a conditional update (If-Match)")
	}

	resp, err := im.PutIfMatch(path, body, etag)
	if err != nil {
		return nil, err
	}

	return redactBody(resp)
}

// patch performs a PATCH and redacts the response.
func (s *service) patch(path string, err error, body any) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	resp, err := s.client.Patch(path, body)
	if err != nil {
		return nil, err
	}

	return redactBody(resp)
}

// del performs a DELETE.
func (s *service) del(path string, err error) error {
	if err != nil {
		return err
	}

	return s.client.Delete(path)
}

// redactBody redacts a JSON response; an empty body (204) stays empty.
func redactBody(b []byte) ([]byte, error) {
	if len(b) == 0 {
		return b, nil
	}

	return redact.JSON(b)
}

// getText performs a GET of a non-JSON document (CSV) and masks every
// value-pattern secret in it, line by line.
func (s *service) getText(path string, err error) ([]byte, error) {
	if err != nil {
		return nil, err
	}

	body, err := s.client.Get(path)
	if err != nil {
		return nil, err
	}

	return []byte(redact.String(string(body))), nil
}
