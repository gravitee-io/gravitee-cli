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

package authstate

import (
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestMarkLoadClear(t *testing.T) {
	cfg := filepath.Join(t.TempDir(), ".gctl", "config.yaml")

	if len(Load(cfg)) != 0 {
		t.Fatal("a missing file is not empty")
	}

	if err := Mark(cfg, "prod", "apim", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}

	if err := Mark(cfg, "lab", "am", time.Unix(0, 0)); err != nil {
		t.Fatal(err)
	}

	got := Load(cfg)
	if got["prod"].Product != "apim" || got["lab"].Product != "am" || got["prod"].At != "1970-01-01T00:00:00Z" {
		t.Fatalf("loaded %v", got)
	}

	st, err := os.Stat(filepath.Join(filepath.Dir(cfg), FileName))
	if err != nil || st.Mode().Perm() != 0o600 {
		t.Fatalf("state file mode: %v %v", err, st)
	}

	if err := Clear(cfg, "prod"); err != nil || len(Load(cfg)) != 1 {
		t.Fatalf("clear prod: %v %v", err, Load(cfg))
	}

	if err := Clear(cfg, "lab"); err != nil {
		t.Fatal(err)
	}

	if _, err := os.Stat(filepath.Join(filepath.Dir(cfg), FileName)); !os.IsNotExist(err) {
		t.Fatal("the empty state file is not removed")
	}

	if err := Clear(cfg, "nothing"); err != nil {
		t.Fatal(err)
	}
}
