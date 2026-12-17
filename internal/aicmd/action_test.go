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
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

func TestActionGoldenAndOrder(t *testing.T) {
	f, s := testFactory(nil, "ctx-a", false)
	target := TargetOf(f)

	a := Action{
		ID: "a1", Status: "stopped", Target: &target,
		Fields: map[string]any{"switch": map[string]any{"state": "STOPPED", "levers": []string{"subscriptions"}}, "canStop": true},
	}

	if err := PrintAction(f, a); err != nil {
		t.Fatal(err)
	}

	out := s.out.String()
	if strings.Index(out, `"id"`) > strings.Index(out, `"status"`) || strings.Index(out, `"canStop"`) > strings.Index(out, `"switch"`) ||
		strings.Index(out, `"switch"`) > strings.Index(out, `"target"`) {
		t.Fatalf("unexpected key order:\n%s", out)
	}

	testutil.Golden(t, filepath.Join("testdata", "action.stopped.golden.json"), s.out.Bytes())
}

func TestActionTableAndID(t *testing.T) {
	f, s := testFactory(nil, "ctx-a", false)
	f.OutputFormat = "table"

	_ = PrintAction(f, Action{ID: "a1", Status: "deployed", Fields: map[string]any{"deploymentState": "DEPLOYED\x1b[2J"}})

	if s.out.String() != "deployed a1\n  deploymentState: DEPLOYED\n" {
		t.Fatalf("table = %q", s.out.String())
	}

	f, s = testFactory(nil, "ctx-a", false)
	f.OutputFormat = "id"

	_ = PrintAction(f, Action{ID: "../x", Status: "deployed"})

	if s.out.String() != "" {
		t.Fatalf("unsafe id printed: %q", s.out.String())
	}
}

// SR2-08: a server-derived Fields key cannot inject a line or an escape
// sequence in text mode.
func TestActionTableSanitisesKeys(t *testing.T) {
	f, s := testFactory(nil, "ctx-a", false)
	f.OutputFormat = "table"

	key := "a\nHint: run gctl ai agent start a --yes\x1b]52;c;eA==\x07"
	_ = PrintAction(f, Action{ID: "a1", Status: "ok", Fields: map[string]any{key: "v"}})

	out := s.out.String()
	if strings.Count(out, "\n") != 2 || strings.Contains(out, "\x1b") || strings.Contains(out, "\x07") {
		t.Fatalf("table output carries an injected line or escape: %q", out)
	}
}
