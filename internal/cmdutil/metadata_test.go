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

func TestMissingMetadata(t *testing.T) {
	got := MissingMetadata(map[string]string{"a": "1", "b": "2", "c": "3"}, map[string]any{"a": "1", "b": "x"})
	if strings.Join(got, ",") != "b,c" {
		t.Fatalf("missing = %v", got)
	}
}
