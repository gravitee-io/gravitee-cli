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
	"bytes"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

// TestRedactWriterRawSwitch: the gctl writer redacts, in the printer layer
// and as text, until its raw switch is on; then it passes bytes through and
// no longer counts as a redacting writer.
func TestRedactWriterRawSwitch(t *testing.T) {
	c := redact.NewCanaries()
	secret := c.Next()
	raw := false

	var buf bytes.Buffer

	w := NewRedactWriter(&buf, func() bool { return raw })

	ro, ok := w.(*ROWriter)
	if !ok || !IsRO(w) || !WritesToRO(w) || ro.Unwrap() != &buf {
		t.Fatal("an active gctl writer is a redacting writer")
	}

	p := New(FormatTable, w, &buf, false, false)
	cols := []Column{{Name: "secret", Value: func(i any) string {
		m, _ := i.(map[string]any)
		v, _ := m["password"].(string)

		return v
	}}}

	if err := p.PrintList([]map[string]any{{"password": secret}}, cols); err != nil || strings.Contains(buf.String(), secret) {
		t.Fatalf("table: %v %q", err, buf.String())
	}

	if _, err := w.Write([]byte("password: " + secret + "\n")); err != nil || strings.Contains(buf.String(), secret) {
		t.Fatalf("text: %v %q", err, buf.String())
	}

	raw = true

	buf.Reset()

	if IsRO(w) || WritesToRO(w) {
		t.Error("with the raw switch on the writer does not redact")
	}

	if err := p.PrintList([]map[string]any{{"password": secret}}, cols); err != nil || !strings.Contains(buf.String(), secret) {
		t.Fatalf("raw table: %v %q", err, buf.String())
	}

	if n, err := w.Write([]byte("password: " + secret + "\n")); err != nil || n == 0 || strings.Count(buf.String(), secret) != 2 {
		t.Fatalf("raw text: %v %q", err, buf.String())
	}
}
