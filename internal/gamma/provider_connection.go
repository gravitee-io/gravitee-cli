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

// ProviderWriteConnection maps a provider connection onto the write shape
// (ProviderConnection) of its type, on a copy. The read shape
// (ProviderConnectionView) differs per type: an anthropic connection reads
// its anthropic-version back under apiVersion but is written with
// anthropicVersion (and has no deploymentName), and a vertex-ai target
// follows from the region, so the write shape has no targetUri. A
// connection already in the write shape maps onto itself, so a manifest
// and a read-back map onto one shape for a compare. Every other key is
// kept as is.
func ProviderWriteConnection(c map[string]any) map[string]any {
	if c == nil {
		return nil
	}

	out := make(map[string]any, len(c))
	for k, v := range c {
		out[k] = v
	}

	switch t, _ := c["type"].(string); t {
	case "anthropic":
		if out["anthropicVersion"] == nil && out["apiVersion"] != nil {
			out["anthropicVersion"] = out["apiVersion"]
		}

		delete(out, "apiVersion")
		delete(out, "deploymentName")
	case "vertex-ai":
		delete(out, "targetUri")
	}

	return out
}

// ProviderWriteShape returns a copy of a provider body (a manifest, or a
// provider as read) whose connection is in the write shape
// (ProviderWriteConnection).
func ProviderWriteShape(p map[string]any) map[string]any {
	conn, ok := p["connection"].(map[string]any)
	if !ok {
		return p
	}

	out := make(map[string]any, len(p))
	for k, v := range p {
		out[k] = v
	}

	out["connection"] = ProviderWriteConnection(conn)

	return out
}
