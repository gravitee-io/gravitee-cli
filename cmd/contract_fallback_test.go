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

package cmd

import (
	"bytes"
	"errors"
	"io"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
)

// SEC3-R3-03: when the effective format cannot be encoded, the error is
// rendered as JSON (then text) instead of leaving stderr empty, so a
// confirmation refusal keeps its plan and confirm token.
func TestRenderContractErrorFallsBack(t *testing.T) {
	isolate(t)

	refusal := clierr.Usage("confirmation required").WithDetails(map[string]any{
		"plan": map[string]any{"description": "name\x7fx\u009b2J"}, "confirmToken": "gct1.1700000000.0123456789abcdef",
	})

	for _, tc := range []struct {
		name, format string
		fail         map[string]bool
		want         string
	}{
		{"yaml fails, json works", "yaml", map[string]bool{"yaml": true}, `"confirmToken": "gct1.1700000000.0123456789abcdef"`},
		{"yaml and json fail, text works", "yaml", map[string]bool{"yaml": true, "json": true}, "Error: confirmation required"},
		{"json fails, text works", "json", map[string]bool{"json": true}, "Error: confirmation required"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			orig := renderError
			t.Cleanup(func() { renderError = orig })

			renderError = func(w io.Writer, e *clierr.Error, format string) error {
				if tc.fail[format] {
					return errors.New("synthetic encoding failure")
				}

				return orig(w, e, format)
			}

			var stderr bytes.Buffer

			f := &factory.Factory{IOStreams: factory.IOStreams{Out: &bytes.Buffer{}, Err: &stderr, In: &bytes.Buffer{}}}
			code := renderContractError(f, nil, refusal, []string{"-o", tc.format})

			if code != 2 || !strings.Contains(stderr.String(), tc.want) {
				t.Fatalf("exit %d, stderr %q; want exit 2 and %q", code, stderr.String(), tc.want)
			}
		})
	}
}

// SEC3-R3-02/03: DEL and C1 controls in details are escaped in both
// structured formats, and yaml no longer fails on them.
func TestRenderContractErrorEscapesDELAndC1(t *testing.T) {
	isolate(t)

	refusal := clierr.Usage("confirmation required").WithDetails(map[string]any{
		"plan": map[string]any{"description": "6.0.0\u009d52;c;ZXZpbA==\u009c\u009b2J\u007f"},
	})

	for _, format := range []string{"json", "yaml"} {
		var stderr bytes.Buffer

		f := &factory.Factory{IOStreams: factory.IOStreams{Out: &bytes.Buffer{}, Err: &stderr, In: &bytes.Buffer{}}}
		renderContractError(f, nil, refusal, []string{"-o", format})

		out := stderr.String()
		if !strings.Contains(out, "52;c;ZXZpbA==") {
			t.Fatalf("%s: the plan description is missing: %q", format, out)
		}

		if strings.ContainsAny(out, "\u007f\u0080\u009b\u009c\u009d") {
			t.Errorf("%s: raw DEL or C1 in stderr: %q", format, out)
		}
	}
}
