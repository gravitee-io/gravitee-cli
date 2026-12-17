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

package printer

import (
	"reflect"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// roOnlyCases are the RO corpus shapes that stay a gctl-ro printer rule
// only: the "key" of a bare API key object (the apiKeys list of a
// subscription is already masked by the key rule). The write binary's apim
// api-key commands exist to show that key to its owner.
var roOnlyCases = map[string]bool{
	"apim v2 api-key page (apim api-key list)": true,
}

// TestROShapesAreMaskedAtIngress: every RO corpus shape except the API key
// is masked by internal/redact alone, so the write binary masks it at
// ingress too (WP9-R3-02); the gctl-ro printer rule is a second layer.
// Every keep pointer survives the ingress rules unchanged.
func TestROShapesAreMaskedAtIngress(t *testing.T) {
	for _, c := range loadROCorpus(t) {
		t.Run(c.Name, func(t *testing.T) {
			canaries := redact.NewCanaries()

			expanded, err := canaries.Expand(c.Input)
			if err != nil {
				t.Fatal(err)
			}

			out, err := redact.JSON(expanded)
			if err != nil {
				t.Fatal(err)
			}

			leaked := canaries.FindIn(string(out))

			switch {
			case roOnlyCases[c.Name] && len(leaked) == 0:
				t.Fatal("an RO-only case is masked at ingress: move it out of roOnlyCases")
			case !roOnlyCases[c.Name] && len(leaked) > 0:
				t.Fatalf("%d canaries survive internal/redact (masked only by the gctl-ro printer)", len(leaked))
			}

			before, after := decodeJSON(t, expanded), decodeJSON(t, out)
			for _, p := range c.Keep {
				b, okB := jsonPointer(before, p)
				a, okA := jsonPointer(after, p)

				if !okB || !okA || !reflect.DeepEqual(a, b) {
					t.Errorf("keep %s changed at ingress: %v -> %v", p, b, a)
				}
			}
		})
	}
}
