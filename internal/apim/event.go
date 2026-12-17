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
	"net/url"
	"strings"

	"gravitee.io/gctl/internal/client"
)

// EventTypePublishAPI is the event type of an API deployment: one is
// written per deploy, with the DEPLOYMENT_NUMBER and DEPLOYMENT_LABEL
// properties, and its id is what a rollback restores.
const EventTypePublishAPI = "PUBLISH_API"

// ListEventsParams holds parameters for listing the events of an API.
type ListEventsParams struct {
	Types   []string
	From    int64
	To      int64
	Page    int
	PerPage int
}

// EventService defines API event (deployment history) operations.
//
// An event's payload is a full API definition, which can hold secrets
// (endpoint credentials, for example). The service removes it from every
// event it returns, so no caller can print it by accident.
type EventService interface {
	ListAPIEvents(apiID string, params ListEventsParams) (*PaginatedResponse, error)
	GetAPIEvent(apiID, eventID string) (json.RawMessage, error)
}

// ListAPIEvents calls GET /management/v2/environments/{env}/apis/{id}/events,
// newest first.
func (s *service) ListAPIEvents(apiID string, p ListEventsParams) (*PaginatedResponse, error) {
	q := url.Values{}
	q.Set("page", client.Itoa(p.Page))
	q.Set("perPage", client.Itoa(p.PerPage))

	if len(p.Types) > 0 {
		q.Set("types", strings.Join(p.Types, ","))
	}

	if p.From != 0 {
		q.Set("from", i64toa(p.From))
	}

	if p.To != 0 {
		q.Set("to", i64toa(p.To))
	}

	data, err := s.client.Get(s.v2(fmt.Sprintf("apis/%s/events?%s", url.PathEscape(apiID), q.Encode())))
	if err != nil {
		return nil, fmt.Errorf("API event list failed: %w", err)
	}

	resp, err := parsePaginatedResponse(data)
	if err != nil {
		return nil, err
	}

	for i, ev := range resp.Data {
		if resp.Data[i], err = withoutPayload(ev); err != nil {
			return nil, err
		}
	}

	return resp, nil
}

// GetAPIEvent calls GET .../apis/{id}/events/{eventId}.
func (s *service) GetAPIEvent(apiID, eventID string) (json.RawMessage, error) {
	data, err := s.client.Get(s.v2(fmt.Sprintf("apis/%s/events/%s", url.PathEscape(apiID), url.PathEscape(eventID))))
	if err != nil {
		return nil, err
	}

	return withoutPayload(data)
}

// withoutPayload removes the payload (a full API definition) from an event.
func withoutPayload(ev []byte) (json.RawMessage, error) {
	var m map[string]json.RawMessage
	if err := json.Unmarshal(ev, &m); err != nil {
		return nil, fmt.Errorf("failed to parse event: %w", err)
	}

	delete(m, "payload")

	out, err := json.Marshal(m)
	if err != nil {
		return nil, fmt.Errorf("failed to encode event: %w", err)
	}

	return out, nil
}
