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

package leaf

import (
	"encoding/json"
	"testing"

	"gravitee.io/gctl/internal/gamma"
)

// FindByName matches the whole name only (a server text search also
// returns near matches) and skips items that do not decode.
func TestFindByName(t *testing.T) {
	p := gamma.Page{Items: []json.RawMessage{
		json.RawMessage(`"not an object"`),
		json.RawMessage(`{"id":"a","name":"dr-conn-2"}`),
		json.RawMessage(`{"id":"b","name":"dr-conn"}`),
	}}

	if id, ok := FindByName(p, "dr-conn"); !ok || id != "b" {
		t.Fatalf("exact: %q %v", id, ok)
	}

	if _, ok := FindByName(p, "dr-con"); ok {
		t.Fatal("a part of a name matched")
	}

	if _, ok := FindByName(gamma.Page{}, "dr-conn"); ok {
		t.Fatal("an empty page matched")
	}
}
