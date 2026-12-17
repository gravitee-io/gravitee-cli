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
	"encoding/json"
	"path/filepath"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/testutil"
)

func decodeCommands(t *testing.T, out string) []cmdmeta.CommandInfo {
	t.Helper()

	var infos []cmdmeta.CommandInfo
	if err := json.Unmarshal([]byte(out), &infos); err != nil {
		t.Fatalf("commands --json is not valid JSON: %v", err)
	}

	return infos
}

func TestCommandsJSONIsValidAndAnnotated(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "commands", "--json", "--prefix", "ai", "--include-hidden")
	if r.code != 0 {
		t.Fatalf("exit = %d, stderr = %s", r.code, r.stderr)
	}

	infos := decodeCommands(t, r.stdout)
	if len(infos) < 55 {
		t.Fatalf("only %d ai leaves listed", len(infos))
	}

	// Read leaves marked ExcludeFromRO (07 P1b-10) are not in gctl-ro.
	excluded := map[string]bool{}

	for _, leaf := range cmdmeta.Leaves(NewRootCmd("test")) {
		if cmdmeta.IsExcludedFromRO(leaf) {
			excluded[cmdmeta.RelPath(leaf)] = true
		}
	}

	if len(excluded) == 0 {
		t.Fatal("no leaf is marked ExcludeFromRO; the check below would be vacuous")
	}

	for _, info := range infos {
		if info.Path == "" || info.Tier == "" || info.MaxTier == "" || !info.Annotated {
			t.Errorf("leaf %q lacks path/tier/max-tier/annotation: %+v", info.Path, info)
		}

		if info.AvailableInReadOnly != (info.MaxTier == cmdmeta.TierRead && !excluded[info.Path]) {
			t.Errorf("leaf %q: availableInReadOnly=%v but maxTier=%s", info.Path, info.AvailableInReadOnly, info.MaxTier)
		}
	}
}

func TestCommandsHidesStubsByDefault(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "commands", "--json", "--prefix", "ai mcp-proxy")
	for _, info := range decodeCommands(t, r.stdout) {
		if info.Hidden {
			t.Errorf("hidden leaf %q listed without --include-hidden", info.Path)
		}
	}
}

func TestCommandsTierFilterAndBadTier(t *testing.T) {
	isolate(t)

	r := runArgs(t, false, "commands", "--json", "--prefix", "ai", "--include-hidden", "--tier", "dangerous")
	for _, info := range decodeCommands(t, r.stdout) {
		if info.Tier != cmdmeta.TierDangerous {
			t.Errorf("leaf %q has tier %s under --tier dangerous", info.Path, info.Tier)
		}
	}

	if r := runArgs(t, false, "commands", "--tier", "bogus"); r.code != 2 {
		t.Fatalf("--tier bogus exit = %d, want 2", r.code)
	}
}

// TestCommandsGoldenPerGroup pins `commands --json` per top-level ai group.
// Each group's golden is owned by the work package that owns the group, so
// no golden is shared between packages.
func TestCommandsGoldenPerGroup(t *testing.T) {
	isolate(t)

	root := NewRootCmd("test")

	ai, _, err := root.Find([]string{"ai"})
	if err != nil {
		t.Fatal(err)
	}

	for _, group := range ai.Commands() {
		if group.Name() == "help" {
			continue
		}

		t.Run(group.Name(), func(t *testing.T) {
			r := runArgs(t, false, "commands", "--json", "--include-hidden", "--prefix", "ai "+group.Name())
			if r.code != 0 {
				t.Fatalf("exit = %d: %s", r.code, r.stderr)
			}

			testutil.Golden(t, filepath.Join("testdata", "commands", group.Name()+".golden.json"), []byte(r.stdout))
		})
	}
}
