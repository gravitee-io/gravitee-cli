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

package llmproxy

import (
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// Every snippet survives the redaction value patterns unchanged: it holds
// placeholders only (api_key="unused", $GRAVITEE_API_KEY), so neither gctl
// nor an output scan may take them for a credential (WP9-R2-05 regression,
// live run of TestL4b5).
func TestSnippetsCarryNoSecretShapedValue(t *testing.T) {
	for _, sdk := range []string{"openai", "anthropic", "curl"} {
		s := snippet(sdk, "https://gw.example.com/llm", "X-Gravitee-Api-Key")
		if redact.String(s) != s {
			t.Errorf("%s snippet matches a secret value pattern", sdk)
		}
	}
}
