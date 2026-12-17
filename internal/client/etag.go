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

package client

import "net/http"

// Read with entity tag (wp15, review V15-4). The APIM management v2 API
// sends an ETag with an API it reads and honours If-Match on its PUT, so a
// read-modify-write can refuse to overwrite a concurrent edit. A client that
// does not implement ETagGetter reads without one; callers then fall back to
// an unconditional write.

// ETagGetter reads an object together with the entity tag (ETag response
// header) the server sent with it; the tag is empty when none was sent.
type ETagGetter interface {
	GetWithETag(path string) ([]byte, string, error)
}

// GetWithETag implements ETagGetter.
func (c *HTTPClient) GetWithETag(path string) ([]byte, string, error) {
	data, header, err := c.doRequestFull(http.MethodGet, path, nil, nil)
	if err != nil {
		return nil, "", err
	}

	return data, header.Get("ETag"), nil
}

// GetWithETag implements ETagGetter: it is recorded as a GET. An inner client
// without ETag support is read with a plain Get and gives no tag.
func (r *RecordingClient) GetWithETag(path string) ([]byte, string, error) {
	if eg, ok := r.Inner.(ETagGetter); ok {
		r.record(http.MethodGet, path, nil)

		return eg.GetWithETag(path)
	}

	data, err := r.Get(path)

	return data, "", err
}

// GetWithETag implements ETagGetter through GetWithETagFunc, or through Get
// (no tag) when it is nil.
func (f *FakeClient) GetWithETag(path string) ([]byte, string, error) {
	if f.GetWithETagFunc != nil {
		return f.GetWithETagFunc(path)
	}

	data, err := f.Get(path)

	return data, "", err
}
