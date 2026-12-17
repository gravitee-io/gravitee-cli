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
	"encoding/json"
	"fmt"
	"sort"
	"strings"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

// Action is the result of a write or dangerous command: the house
// {id,status} plus the OBSERVED fields read back after the call (01 §4.5),
// the target and the invocation id.
type Action struct {
	Fields map[string]any
	Target *Target
	ID     string
	Status string
}

// MarshalJSON emits id, status, the extra fields sorted by key, then target
// and invocationId, so the output is deterministic.
func (a Action) MarshalJSON() ([]byte, error) {
	var buf bytes.Buffer

	buf.WriteByte('{')

	write := func(key string, v any) error {
		if buf.Len() > 1 {
			buf.WriteByte(',')
		}

		k, _ := json.Marshal(key)

		val, err := json.Marshal(v)
		if err != nil {
			return err
		}

		buf.Write(k)
		buf.WriteByte(':')
		buf.Write(val)

		return nil
	}

	_ = write("id", a.ID)
	_ = write("status", a.Status)

	keys := make([]string, 0, len(a.Fields))
	for k := range a.Fields {
		if k != "id" && k != "status" && k != "target" && k != "invocationId" {
			keys = append(keys, k)
		}
	}

	sort.Strings(keys)

	for _, k := range keys {
		if err := write(k, a.Fields[k]); err != nil {
			return nil, fmt.Errorf("failed to encode %q: %w", k, err)
		}
	}

	if a.Target != nil {
		_ = write("target", a.Target)
	}

	_ = write("invocationId", InvocationID())

	buf.WriteByte('}')

	return buf.Bytes(), nil
}

// PrintAction prints an action result: JSON/YAML document, the id for -o id
// (only when it passes ValidatePrintableID), otherwise "<status> <id>" plus one
// "key: value" line per observed field. Keys and values are both sanitised:
// a key may come from the server (SEC-10).
func PrintAction(f *factory.Factory, a Action) error {
	p := NewPrinter(f)
	if p.quiet {
		return nil
	}

	switch p.format {
	case printer.FormatJSON, printer.FormatYAML:
		return p.Value(a)
	case printer.FormatID:
		if client.ValidatePrintableID(a.ID) != nil {
			p.Warn("the id is unsafe to print")

			return nil
		}

		_, err := p.out.Write([]byte(a.ID + "\n"))

		return err
	}

	var b strings.Builder

	fmt.Fprintf(&b, "%s %s\n", Cell(a.Status), Cell(a.ID))

	keys := make([]string, 0, len(a.Fields))
	for k := range a.Fields {
		keys = append(keys, k)
	}

	sort.Strings(keys)

	for _, k := range keys {
		fmt.Fprintf(&b, "  %s: %s\n", Cell(k), Cell(fmt.Sprint(a.Fields[k])))
	}

	_, err := p.out.Write([]byte(b.String()))

	return err
}
