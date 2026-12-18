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

package api

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const fakeSecret = "fake-upstream-bearer-value"

func exportFactory(t *testing.T, ro bool) (*factory.Factory, *bytes.Buffer) {
	t.Helper()

	var errb bytes.Buffer

	f := &factory.Factory{
		IOStreams:    factory.IOStreams{Out: &bytes.Buffer{}, Err: &errb},
		OutputFormat: printer.FormatJSON,
		ReadOnly:     ro,
	}
	f.SetAPIMService(&apim.MockService{ExportAPIFunc: func(string, []string) (json.RawMessage, error) {
		return json.RawMessage(`{"api":{"id":"a-1","clientSecret":"` + fakeSecret + `"}}`), nil
	}})

	return f, &errb
}

// TestExportToFile: -f writes the export with its values to a new 0600 file
// (gctl), the redacted export (gctl-ro); an existing path needs --force, a
// symbolic link or a directory is refused.
func TestExportToFile(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "a.json")

	f, errb := exportFactory(t, false)
	if err := runExport(f, "a-1", &exportOptions{file: path}); err != nil {
		t.Fatal(err)
	}

	data, _ := os.ReadFile(path)
	info, err := os.Stat(path)

	if err != nil || info.Mode().Perm() != 0o600 || !strings.Contains(string(data), fakeSecret) || !strings.Contains(errb.String(), path) {
		t.Fatalf("file %q (%v), note %q", data, err, errb.String())
	}

	if err := runExport(f, "a-1", &exportOptions{file: path}); err == nil {
		t.Error("an existing file needs --force")
	}

	if err := runExport(f, "a-1", &exportOptions{file: path, force: true}); err != nil {
		t.Errorf("--force: %v", err)
	}

	link := filepath.Join(dir, "link.json")
	if err := os.Symlink(path, link); err != nil {
		t.Fatal(err)
	}

	if err := runExport(f, "a-1", &exportOptions{file: link, force: true}); err == nil {
		t.Error("a symbolic link must be refused")
	}

	if err := runExport(f, "a-1", &exportOptions{file: dir, force: true}); err == nil {
		t.Error("a directory must be refused")
	}

	if err := runExport(f, "a-1", &exportOptions{file: filepath.Join(dir, "missing", "a.json")}); err == nil {
		t.Error("a missing directory must be refused")
	}

	roPath := filepath.Join(dir, "ro.json")
	fro, _ := exportFactory(t, true)

	if err := runExport(fro, "a-1", &exportOptions{file: roPath}); err != nil {
		t.Fatal(err)
	}

	if data, _ := os.ReadFile(roPath); strings.Contains(string(data), fakeSecret) || !json.Valid(data) {
		t.Errorf("gctl-ro must write the redacted export: %q", data)
	}

	f.OutputFormat = "bogus"
	if err := runExport(f, "a-1", &exportOptions{file: filepath.Join(dir, "b.json")}); err == nil {
		t.Error("an invalid format is refused before any file is made")
	}

	if _, err := os.Stat(filepath.Join(dir, "b.json")); err == nil {
		t.Error("no file for an invalid format")
	}
}
