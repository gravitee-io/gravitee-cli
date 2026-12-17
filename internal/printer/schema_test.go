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
	"encoding/json"
	"io"
	"strings"
	"testing"
)

const schemaDoc = `{"definitions":{"authConfigurationToken":{"title":"Token","type":"object",
"properties":{"value":{"type":"string","title":"Token value","default":"tok-default-1234567"}}}},
"properties":{"token":{"$ref":"#/definitions/authConfigurationToken"},"password":{"type":"string","format":"password"}}}`

// wrapper stands for the gctl ai scrub writer around the gctl-ro writer.
type wrapper struct{ w io.Writer }

func (w wrapper) Write(p []byte) (int, error) { return w.w.Write(p) }
func (w wrapper) Unwrap() io.Writer           { return w.w }

func checkSchemaOut(t *testing.T, out string) {
	t.Helper()

	for _, keep := range []string{"#/definitions/authConfigurationToken", "Token value", `"format": "password"`} {
		if !strings.Contains(out, keep) && !strings.Contains(out, strings.ReplaceAll(keep, `"`, "")) {
			t.Errorf("the schema lost %s:\n%s", keep, out)
		}
	}

	if strings.Contains(out, "tok-default-1234567") || strings.Contains(out, "********-1") {
		t.Errorf("the schema holds a value or a masked key:\n%s", out)
	}
}

// FB-25: gctl-ro prints a schema with the schema rule, not its generic layer.
func TestPrintSchemaOnTheROWriterKeepsTheVocabulary(t *testing.T) {
	for _, format := range []string{FormatJSON, FormatYAML, FormatTable} {
		var buf bytes.Buffer

		p := New(format, NewROWriter(&buf), io.Discard, false, false)
		if err := p.PrintSchema(json.RawMessage(schemaDoc)); err != nil {
			t.Fatal(err)
		}

		checkSchemaOut(t, buf.String())
	}

	// The control: the generic RO layer masks the vocabulary.
	var buf bytes.Buffer

	p := New(FormatJSON, NewROWriter(&buf), io.Discard, false, false)
	if err := p.PrintDetail(json.RawMessage(schemaDoc)); err != nil {
		t.Fatal(err)
	}

	if strings.Contains(buf.String(), "Token value") {
		t.Fatalf("the control kept the vocabulary; the test no longer proves anything:\n%s", buf.String())
	}
}

func TestWriteSchemaFindsTheROWriterBelowAWrapper(t *testing.T) {
	v, err := SchemaDocument([]byte(schemaDoc))
	if err != nil {
		t.Fatal(err)
	}

	data, _ := json.MarshalIndent(v, "", "  ")

	var buf bytes.Buffer

	ro := NewROWriter(&buf)
	if err := WriteSchema(wrapper{ro}, data); err != nil {
		t.Fatal(err)
	}

	checkSchemaOut(t, buf.String())

	if w, _ := ro.(*ROWriter); w == nil || w.rendered {
		t.Fatal("the RO writer stays marked after the write")
	}

	// A plain writer is written as is.
	buf.Reset()

	if err := WriteSchema(wrapper{&buf}, data); err != nil || buf.String() != string(data) {
		t.Fatalf("plain writer: %v", err)
	}
}

func TestSchemaDocumentInputs(t *testing.T) {
	for _, in := range []any{[]byte(schemaDoc), json.RawMessage(schemaDoc), map[string]any{"properties": map[string]any{}}} {
		if _, err := SchemaDocument(in); err != nil {
			t.Errorf("SchemaDocument(%T): %v", in, err)
		}
	}

	if _, err := SchemaDocument([]byte("{")); err == nil {
		t.Error("a broken document must fail")
	}

	if _, err := SchemaDocument(func() {}); err == nil {
		t.Error("a value that cannot be encoded must fail")
	}

	var buf bytes.Buffer

	if err := New(FormatJSON, &buf, io.Discard, true, false).PrintSchema([]byte(schemaDoc)); err != nil || buf.Len() != 0 {
		t.Fatalf("quiet printed %q (%v)", buf.String(), err)
	}

	if err := New(FormatJSON, &buf, io.Discard, false, false).PrintSchema([]byte("{")); err == nil {
		t.Fatal("PrintSchema of a broken document must fail")
	}

	if err := New(FormatID, &buf, io.Discard, false, false).PrintSchema([]byte(`{"id":"jwt"}`)); err != nil || strings.TrimSpace(buf.String()) != "jwt" {
		t.Fatalf("-o id printed %q (%v)", buf.String(), err)
	}
}
