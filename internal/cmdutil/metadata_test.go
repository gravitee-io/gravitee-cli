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

package cmdutil

import (
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/redact"
)

func TestMetadataFlagsParse(t *testing.T) {
	if md, err := (MetadataFlags{}).Parse(nil); md != nil || err != nil {
		t.Fatalf("no flags: %v %v", md, err)
	}

	file := filepath.Join(t.TempDir(), "md.json")
	_ = os.WriteFile(file, []byte(`{"team":"a","tier":"gold"}`), 0o600)

	md, err := MetadataFlags{Pairs: []string{"team=b", "url=https://x.example.com/?a=b"}, File: file}.Parse(nil)
	if err != nil || !reflect.DeepEqual(md, map[string]string{"team": "b", "tier": "gold", "url": "https://x.example.com/?a=b"}) {
		t.Fatalf("merge: %v %v", md, err)
	}

	if md, err = (MetadataFlags{File: "-"}).Parse(strings.NewReader(`{"k":"v"}`)); err != nil || md["k"] != "v" {
		t.Fatalf("stdin: %v %v", md, err)
	}

	if md, err = (MetadataFlags{Pairs: []string{"empty="}}).Parse(nil); err != nil || md["empty"] != "" {
		t.Fatalf("empty value: %v %v", md, err)
	}

	for _, bad := range []MetadataFlags{
		{Pairs: []string{"novalue"}},
		{Pairs: []string{"=v"}},
		{Pairs: []string{"k=1", "k=2"}},
		{File: "-"},
	} {
		in := strings.NewReader(`{"n":1}`)
		if _, err := bad.Parse(in); err == nil {
			t.Errorf("%+v: no error", bad)
		}
	}
}

// A --metadata value that holds the mask (a printed value pasted back) is
// refused; every value parsed is a known secret, scrubbed from output.
func TestMetadataFlagsMasksAndKnownSecrets(t *testing.T) {
	t.Cleanup(redact.ResetKnown)

	if _, err := (MetadataFlags{Pairs: []string{"backend_creds=" + redact.Mask}}).Parse(nil); err == nil ||
		!strings.Contains(err.Error(), "backend_creds") {
		t.Fatalf("masked pair: %v", err)
	}

	if _, err := (MetadataFlags{Pairs: []string{"sfdc_pw=hunter2-long-value"}}).Parse(nil); err != nil {
		t.Fatal(err)
	}

	if got := redact.ScrubKnownString("echo hunter2-long-value"); strings.Contains(got, "hunter2") {
		t.Fatalf("not registered: %s", got)
	}
}

func TestMaskMetadata(t *testing.T) {
	md := map[string]any{"backend_creds": "user1:Pa55w0rdLongValue", "tier": "gold"}

	if got := MaskMetadata(md, false); got["backend_creds"] != redact.Mask || got["tier"] != redact.Mask || len(got) != 2 {
		t.Fatalf("masked = %v", got)
	}

	if got := MaskMetadata(md, true); got["backend_creds"] != "user1:Pa55w0rdLongValue" {
		t.Fatalf("shown = %v", got)
	}

	if MaskMetadata(nil, false) != nil {
		t.Fatal("nil metadata")
	}
}

func TestMaskMetadataJSON(t *testing.T) {
	in := []byte(`{"id":"s1","metadata":{"backend_creds":"user1:Pa55w0rdLongValue"}}`)

	if out := string(MaskMetadataJSON(in, false)); strings.Contains(out, "Pa55w0rd") || !strings.Contains(out, `"backend_creds":"`+redact.Mask+`"`) {
		t.Fatalf("masked = %s", out)
	}

	for _, keep := range [][]byte{[]byte(`{"id":"s1"}`), []byte(`not json`)} {
		if out := MaskMetadataJSON(keep, false); string(out) != string(keep) {
			t.Fatalf("changed %s", out)
		}
	}

	if out := MaskMetadataJSON(in, true); string(out) != string(in) {
		t.Fatalf("shown = %s", out)
	}
}

func TestMissingMetadata(t *testing.T) {
	got := MissingMetadata(map[string]string{"a": "1", "b": "2", "c": "3"}, map[string]any{"a": "1", "b": "x"})
	if strings.Join(got, ",") != "b,c" {
		t.Fatalf("missing = %v", got)
	}
}
