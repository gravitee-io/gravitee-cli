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

package aicmd

import (
	"bytes"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/printer"
)

// SEC-9: on gctl-ro an API key's "key" is masked in -o yaml as in -o json
// (the shape rule needs the structure, which the line layer does not
// see), also through the known-secret scrubber; gctl prints it.
func TestValueYAMLAppliesTheROShapeRule(t *testing.T) {
	const canary = "apikey-yaml-canary-0123456789"

	doc := map[string]any{"id": "c1", "key": canary, "revoked": false, "expired": false}

	for _, format := range []string{printer.FormatYAML, printer.FormatJSON} {
		var buf bytes.Buffer

		p := &Printer{out: NewScrubWriter(printer.NewROWriter(&buf)), format: format}
		if err := p.Value(doc); err != nil {
			t.Fatal(err)
		}

		if strings.Contains(buf.String(), canary) || !strings.Contains(buf.String(), "c1") {
			t.Fatalf("%s on gctl-ro: %s", format, buf.String())
		}
	}

	var plain bytes.Buffer

	p := &Printer{out: &plain, format: printer.FormatYAML}
	if err := p.Value(doc); err != nil || !strings.Contains(plain.String(), canary) {
		t.Fatalf("gctl yaml: %v %s", err, plain.String())
	}
}
