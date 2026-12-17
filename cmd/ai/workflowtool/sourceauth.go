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
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/mcpcli"
	"gravitee.io/gctl/internal/redact"
)

// Completion r2s5 (spike WP3-R2S5-1): AIM stores a sourceAuth entry whose
// sourceRef no Arazzo source has, or whose auth profile does not exist, and
// refuses it only at publish; it derives the stored entityId from ANY given
// entityId as it does from a name (workflow-tool.<slug>), so the value a get
// shows, sent back, becomes workflow-tool.workflow-tool-<slug>.

// apimAPIPrefix is the Arazzo source URL of an API proxy.
const apimAPIPrefix = "apim://api/"

// sourceAuthKeys are the keys of one sourceAuth entry.
var sourceAuthKeys = []string{"sourceRef", "apiEntityId", "authProfileId"}

// entityRequest turns a given entityId into the value to send and the
// entityId AIM will store: a leading "workflow-tool." (any case) is dropped
// before sending, since AIM slugs and prefixes what it is given.
func entityRequest(given string) (send, stored string, err error) {
	send = strings.TrimSpace(given)
	if len(send) >= len(entityPrefix) && strings.EqualFold(send[:len(entityPrefix)], entityPrefix) {
		send = send[len(entityPrefix):]
	}

	stored = entitySlug(send)
	if stored == entityPrefix {
		return "", "", clierr.Usage("entityId %q has no letter or digit to keep", aicmd.Cell(given)).
			WithHint("an entityId is stored as workflow-tool.<lower-case slug>; omit it to derive it from the name")
	}

	return send, stored, nil
}

// arazzoSources returns the source names of an Arazzo document and the API
// id of each apim://api/<id> source; ok is false when the document does not
// parse or names no source (the server judges it then).
func arazzoSources(draft string) (map[string]string, bool) {
	raw, err := mcpcli.ParseDocument([]byte(draft))
	if err != nil {
		return nil, false
	}

	var doc struct {
		SourceDescriptions []struct {
			Name string `json:"name"`
			URL  string `json:"url"`
		} `json:"sourceDescriptions"`
	}

	if json.Unmarshal(raw, &doc) != nil || len(doc.SourceDescriptions) == 0 {
		return nil, false
	}

	out := map[string]string{}
	for _, s := range doc.SourceDescriptions {
		out[s.Name] = strings.TrimPrefix(s.URL, apimAPIPrefix)
		if !strings.HasPrefix(s.URL, apimAPIPrefix) {
			out[s.Name] = ""
		}
	}

	return out, true
}

// authEntry is one checked sourceAuth entry.
type authEntry struct {
	ref, api, profile string
}

// parseSourceAuth checks the shape of a sourceAuth value (exit 2): a list
// of objects with only the three keys, a non-blank sourceRef and
// apiEntityId (AIM: "must not be blank"), an authProfileId that is a UUID
// when present (AIM: 400), and one entry per sourceRef.
func parseSourceAuth(v any) ([]authEntry, error) {
	list, ok := v.([]any)
	if !ok {
		return nil, clierr.Usage("sourceAuth must be a list of {sourceRef, apiEntityId, authProfileId?}")
	}

	out := make([]authEntry, 0, len(list))

	for i, raw := range list {
		e, err := parseAuthEntry(i, raw)
		if err != nil {
			return nil, err
		}

		if slices.ContainsFunc(out, func(o authEntry) bool { return o.ref == e.ref }) {
			return nil, clierr.Usage("sourceAuth names source %q twice", aicmd.Cell(e.ref))
		}

		out = append(out, e)
	}

	return out, nil
}

// parseAuthEntry checks sourceAuth entry i.
func parseAuthEntry(i int, raw any) (authEntry, error) {
	m, isObj := raw.(map[string]any)
	if !isObj {
		return authEntry{}, clierr.Usage("sourceAuth[%d] is not an object", i)
	}

	vals := map[string]string{}

	for k, val := range m {
		if !slices.Contains(sourceAuthKeys, k) {
			return authEntry{}, clierr.Usage("sourceAuth[%d] has key %q; an entry takes %v", i, aicmd.Cell(k), sourceAuthKeys)
		}

		s, isStr := val.(string)
		if !isStr {
			return authEntry{}, clierr.Usage("sourceAuth[%d].%s must be a string", i, k)
		}

		vals[k] = s
	}

	e := authEntry{ref: vals["sourceRef"], api: vals["apiEntityId"], profile: vals["authProfileId"]}

	if strings.TrimSpace(e.ref) == "" || strings.TrimSpace(e.api) == "" {
		return authEntry{}, clierr.Usage("sourceAuth[%d] needs a sourceRef and an apiEntityId", i).
			WithHint("sourceRef is the name of an Arazzo sourceDescription; apiEntityId the id of its API")
	}

	if _, present := m["authProfileId"]; present && client.ValidateUUID(e.profile) != nil {
		return authEntry{}, clierr.Usage("sourceAuth[%d].authProfileId %q is not an auth profile id (a UUID)", i, aicmd.Cell(e.profile)).
			WithHint("list them with 'gctl ai auth-profile list -o id'")
	}

	return e, nil
}

// checkSourceAuth checks a sourceAuth value against the Arazzo document it
// will be published with, before any write (exit 2): every sourceRef must
// name one of its sources (publish refuses an unknown one) and, when
// profiles is set, every authProfileId must name an auth profile (publish
// refuses a missing one). It returns plan notes.
func checkSourceAuth(f *factory.Factory, v any, draft string, profiles bool) ([]string, error) {
	entries, err := parseSourceAuth(v)
	if err != nil {
		return nil, err
	}

	sources, parsed := arazzoSources(draft)
	notes := []string{}

	for _, e := range entries {
		api, known := sources[e.ref]
		if parsed && !known {
			return nil, clierr.Usage("sourceAuth names source %q; the Arazzo document has no such sourceDescription", aicmd.Cell(e.ref)).
				WithHint("use a sourceDescriptions[].name of the document (publish refuses an unknown one); send sourceAuth and draftArazzo together to change both")
		}

		if api != "" && api != e.api {
			notes = append(notes, fmt.Sprintf("sourceAuth %s: apiEntityId %s is not the API of the source (%s); AIM matches the credential by sourceRef",
				e.ref, aicmd.Cell(e.api), aicmd.Cell(api)))
		}

		if e.profile == "" {
			notes = append(notes, "sourceAuth "+e.ref+": no authProfileId: the steps call the API without a credential")

			continue
		}

		if profiles {
			if _, err := f.AI().GetAuthProfile(e.profile); err != nil {
				if mcpcli.IsNotFound(err) {
					return nil, clierr.Usage("sourceAuth %s: auth profile %s does not exist", aicmd.Cell(e.ref), aicmd.Cell(e.profile)).
						WithHint("list them with 'gctl ai auth-profile list'; publish refuses a missing one")
				}

				return nil, err
			}
		}

		notes = append(notes, "sourceAuth "+e.ref+": auth profile "+e.profile+" (a studio copies the credential when it is saved: "+
			"after a rotation, save each studio that serves the tool again)")
	}

	return notes, nil
}

// readBackKeys requires every key of want to read back as sent (strings
// up to surrounding white space); a string the server returns masked (a credential in free text, SEC-WP3-02) cannot
// be compared and is skipped.
func readBackKeys(after, want map[string]any) error {
	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}

	slices.Sort(keys)

	for _, k := range keys {
		got, isStr := after[k].(string)
		if isStr && strings.Contains(got, redact.Mask) {
			continue
		}

		// A document may come back without its trailing newline.
		if sent, ok := want[k].(string); ok && isStr && strings.TrimSpace(sent) == strings.TrimSpace(got) {
			continue
		}

		if mcpcli.Changed(after[k], want[k]) {
			return mcpcli.ReadbackMismatch("%s does not show the value sent", k)
		}
	}

	return nil
}
