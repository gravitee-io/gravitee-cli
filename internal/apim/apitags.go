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
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
)

// TagLister lists the organization's sharding tags.
type TagLister interface {
	ListTags() (json.RawMessage, error)
}

// APITagService is what setting the sharding tags of an API needs.
type APITagService interface {
	ListTags() (json.RawMessage, error)
	GetAPIWithETag(apiID string) (json.RawMessage, string, error)
	UpdateAPIIfMatch(apiID string, body json.RawMessage, etag string) (json.RawMessage, error)
}

type orgTag struct {
	ID  string `json:"id"`
	Key string `json:"key"`
}

// ResolveTagKeys maps each reference (a key or an id) to the tag's key,
// without repeats, and fails with exit 5 on one the organization does not
// have. No reference sends no request.
func ResolveTagKeys(svc TagLister, refs []string) ([]string, error) {
	keys := []string{}
	if len(refs) == 0 {
		return keys, nil
	}

	data, err := svc.ListTags()
	if err != nil {
		return nil, err
	}

	var tags []orgTag

	if err := json.Unmarshal(data, &tags); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	for _, ref := range refs {
		i := slices.IndexFunc(tags, func(t orgTag) bool { return t.Key == ref || t.ID == ref })
		if i < 0 {
			return nil, clierr.NotFound("sharding tag %q not found", clierr.Sanitize(ref)).
				WithHint("list the tags with 'gctl apim tag list', or create it with 'gctl apim tag create " + clierr.Sanitize(ref) + "'")
		}

		key := tags[i].Key
		if key == "" {
			key = tags[i].ID
		}

		if !slices.Contains(keys, key) {
			keys = append(keys, key)
		}
	}

	return keys, nil
}

// SetAPITags replaces the sharding tags of an API: it reads the API with
// its entity tag, sets "tags" and sends the definition back with If-Match
// (management v2 PUT). It reports false and sends nothing when the tags
// are already these; a 412 (the API changed in between) is exit 6.
func SetAPITags(svc APITagService, apiID string, keys []string) (bool, error) {
	data, etag, err := svc.GetAPIWithETag(apiID)
	if err != nil {
		return false, err
	}

	// UseNumber: the definition goes back as read, numbers included.
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var api map[string]any
	if err = dec.Decode(&api); err != nil {
		return false, fmt.Errorf("failed to parse response: %w", err)
	}

	cur := StringList(api["tags"])
	slices.Sort(cur)

	want := slices.Clone(keys)
	slices.Sort(want)

	if slices.Equal(cur, want) {
		return false, nil
	}

	api["tags"] = keys

	body, err := json.Marshal(api)
	if err != nil {
		return false, fmt.Errorf("failed to encode the API: %w", err)
	}

	if _, err := svc.UpdateAPIIfMatch(apiID, body, etag); err != nil {
		var apiErr *client.APIError
		if errors.As(err, &apiErr) && apiErr.Status == http.StatusPreconditionFailed {
			return false, clierr.Conflict("API %q was changed since gctl read it; its tags were not set", clierr.Sanitize(apiID)).
				WithHint("set them with 'gctl apim api set-tags " + apiID + " --tag <key>': it reads the current definition again")
		}

		return false, err
	}

	return true, nil
}
