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

package workflowtool

import (
	"errors"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/mcpcli"
)

// Completion r1s5 checks (spikes WP3-COMPL-17/18): AIM answers a malformed
// id with 400, refuses a create whose entityId another tool holds (409) but
// lets a PUT give a tool the name or entityId of another one, lets a PUT set
// status ACTIVE on a tool that was never published, and stores an empty
// draftArazzo.

const entityPrefix = "workflow-tool."

// checkID refuses (exit 2, no call) an id that is not a UUID: AIM answers
// a malformed one with 400.
func checkID(id string) error {
	if client.ValidateUUID(id) != nil {
		return clierr.Usage("%q is not a workflow tool id (a UUID)", aicmd.Cell(id)).
			WithHint("list the ids with 'gctl ai workflow-tool list -o id'")
	}

	return nil
}

// entitySlug is the entityId AIM derives from a name on create
// (WP3-COMPL-17): lower case, trimmed, every run of characters other than
// a-z, 0-9, '_' and '-' becomes one '-'. A miss here is still caught by the
// server's 409.
func entitySlug(name string) string {
	var b strings.Builder

	dash := false

	for _, r := range strings.ToLower(strings.TrimSpace(name)) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') || r == '_' || r == '-' {
			b.WriteRune(r)

			dash = r == '-'

			continue
		}

		if !dash && b.Len() > 0 {
			b.WriteByte('-')

			dash = true
		}
	}

	return entityPrefix + strings.TrimRight(b.String(), "-")
}

// catalogEntity is the entityId of the catalog tool a publish mints from a
// workflow tool's entityId (mcp-tool.<suffix>, WP3-COMPL-18).
func catalogEntity(entityID string) string {
	return "mcp-tool." + strings.TrimPrefix(entityID, entityPrefix)
}

// clash is a workflow tool that already holds a name or an entityId.
type clash struct {
	id, name, entityID, key string
}

// findClash lists every workflow tool and returns the first one other than
// self whose name (any case, trimmed) equals name or whose entityId (any
// case) equals entityID. An empty name or entityID is not compared.
func findClash(f *factory.Factory, self, name, entityID string) (*clash, error) {
	page, err := f.AI().ListWorkflowTools(gamma.ListOpts{All: true})
	if err != nil {
		return nil, err
	}

	for _, raw := range page.Items {
		t := mcpcli.Object(raw)

		c := &clash{id: mcpcli.Str(t, "id"), name: mcpcli.Str(t, "name"), entityID: mcpcli.Str(t, "entityId")}
		if c.id == self {
			continue
		}

		switch {
		case entityID != "" && strings.EqualFold(c.entityID, entityID):
			c.key = "entityId"
		case name != "" && strings.EqualFold(strings.TrimSpace(c.name), strings.TrimSpace(name)):
			c.key = "name"
		default:
			continue
		}

		return c, nil
	}

	return nil, nil
}

// err is the exit-6 refusal of a clash, before any write.
func (c *clash) err() error {
	return clierr.Conflict("workflow tool %s already has this %s", aicmd.Cell(c.id), c.key).
		WithDetails(map[string]any{"id": c.id, "name": c.name, "entityId": c.entityID}).
		WithHint("change it with 'gctl ai workflow-tool update " + mcpcli.HintID(c.id, "<toolId>") + " -f <patch>', or choose another " + c.key)
}

// refuseClash returns the clash error, if any.
func refuseClash(f *factory.Factory, self, name, entityID string) error {
	c, err := findClash(f, self, name, entityID)
	if err != nil {
		return err
	}

	if c != nil {
		return c.err()
	}

	return nil
}

// checkKeys refuses (exit 2) a body that sets status (only publish makes a
// tool ACTIVE: a PUT would mark an unpublished tool ACTIVE, PG-WP3-9), a
// blank name or an empty or non-string draftArazzo.
func checkKeys(body map[string]any, needDraft bool) error {
	if _, ok := body["status"]; ok {
		return clierr.Usage("status cannot be set: it follows publish").
			WithHint("publish with 'gctl ai workflow-tool publish <id>'; a status set by hand would show a tool as ACTIVE that is not published")
	}

	if v, ok := body["name"]; ok {
		if s, isStr := v.(string); !isStr || strings.TrimSpace(s) == "" {
			return clierr.Usage("the workflow tool name must be a non-empty string")
		}
	}

	if v, ok := body["draftArazzo"]; ok || needDraft {
		if s, isStr := v.(string); !isStr || strings.TrimSpace(s) == "" {
			return clierr.Usage("draftArazzo must be a non-empty Arazzo document (a YAML or JSON string)").
				WithHint("pass --arazzo-file <file>; an empty draft would replace the stored one")
		}
	}

	return nil
}

// isConflict reports a 409 answer.
func isConflict(err error) bool {
	var apiErr *client.APIError

	return errors.As(err, &apiErr) && apiErr.Status == 409
}
