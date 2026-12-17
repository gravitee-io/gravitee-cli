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

package mcpcli

import (
	"errors"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

func TestTagFailedAfterCreate(t *testing.T) {
	if TagFailedAfterCreate(nil, "p1", []string{"a"}) != nil {
		t.Fatal("nil error must stay nil")
	}

	plain := errors.New("x")
	if !errors.Is(TagFailedAfterCreate(plain, "", []string{"a"}), plain) {
		t.Fatal("no id: the error must pass through unchanged")
	}

	src := clierr.Conflict("etag moved").WithHint("retry").WithDetails(map[string]any{"etag": "e1", "id": "other"})
	ce := clierr.Classify(TagFailedAfterCreate(src, "p1", []string{"a", "b"}))

	if ce.Code != clierr.CodeConflict || !strings.Contains(ce.Message, "MCP proxy p1 was created") ||
		!strings.Contains(ce.Message, "[a,b]") || !strings.Contains(ce.Message, "etag moved") ||
		!strings.Contains(ce.Hint, "set-tags p1 --tag a --tag b") || !strings.HasSuffix(ce.Hint, ". retry") {
		t.Fatalf("wrapped %+v", ce)
	}

	if d, _ := ce.Details.(map[string]any); d["id"] != "p1" || d["etag"] != "e1" {
		t.Fatalf("details %v", ce.Details)
	}

	if src.Message != "etag moved" {
		t.Fatalf("the source error was changed: %q", src.Message)
	}

	other := clierr.Invalid("bad").WithDetails([]string{"d"})
	if d, _ := clierr.Classify(TagFailedAfterCreate(other, "p1", []string{"a"})).Details.(map[string]any); d["id"] != "p1" || d["cause"] == nil {
		t.Fatalf("non-map details %v", d)
	}
}
