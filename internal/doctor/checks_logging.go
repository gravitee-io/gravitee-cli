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

package doctor

func init() {
	register(Check{
		ID: "AI-LOG-001", Severity: SeverityWarning, Title: "No payload logging on AI APIs", Requires: []string{"aim"}, APIScoped: true,
		Description: "Payload logging is off (v2 API detail analytics.logging.content.payload and messagePayload, read " +
			"in memory; the list item does not carry them, 05 F7): logged payloads keep raw prompts and tool output " +
			"even with PII filtering.",
		Run: checkPayloadLogging,
	})
}

// payloadLogging reports which payload logging flags are on in a v2 detail.
func payloadLogging(detail map[string]any) map[string]bool {
	analytics, _ := detail["analytics"].(map[string]any)
	logging, _ := analytics["logging"].(map[string]any)
	content, _ := logging["content"].(map[string]any)

	on := map[string]bool{}

	for _, k := range []string{"payload", "messagePayload"} {
		if v, _ := content[k].(bool); v {
			on[k] = true
		}
	}

	return on
}

func checkPayloadLogging(e *Env) []Finding {
	c, _ := Lookup("AI-LOG-001")

	apis, err := e.AIAPIs()
	if err != nil {
		return []Finding{e.skipErr(c, err)}
	}

	details, errs, _ := e.Details()
	firstAbort(errs)

	var out []Finding

	for _, a := range apis {
		if errs[a.ID] != nil {
			continue
		}

		on := payloadLogging(details[a.ID])
		if len(on) == 0 {
			continue
		}

		evidence := map[string]any{}
		for k := range on {
			evidence["analytics.logging.content."+k] = true
		}

		out = append(out, fail(c, c.Severity, "payload logging is on: raw prompts, completions or tool output are stored",
			apiResource(a), evidence, []string{"gctl", "ai", "status"},
			[]string{"gctl", "ai", "deployable", "get", "{id}"}, a.ID))
	}

	out = append(out, detailSkips(e, c, errs)...)

	if len(out) == 0 {
		return []Finding{pass(c, "no AI API logs payloads ("+plural(len(apis), "API", "APIs")+" checked)")}
	}

	return out
}
