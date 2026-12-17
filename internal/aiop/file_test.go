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

package aiop

import (
	"os"
	"path/filepath"
	"testing"
)

// V11-04: the create step itself refuses a path that appeared after the
// Lstat check (O_EXCL), so a file or link planted in between is never
// opened or truncated.
func TestCreateExclusiveRefusesAPathThatAppeared(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "export.csv")

	if err := os.WriteFile(path, []byte("planted"), 0o600); err != nil {
		t.Fatal(err)
	}

	if f, err := createExclusive(path); err == nil {
		_ = f.Close()

		t.Fatal("an existing file was opened")
	}

	if b, _ := os.ReadFile(path); string(b) != "planted" { //nolint:gosec // test file
		t.Fatal("the planted file was changed")
	}

	target := filepath.Join(dir, "target")
	link := filepath.Join(dir, "link")

	if err := os.Symlink(target, link); err != nil {
		t.Fatal(err)
	}

	if f, err := createExclusive(link); err == nil {
		_ = f.Close()

		t.Fatal("a dangling symbolic link was followed")
	}

	if _, err := os.Stat(target); !os.IsNotExist(err) {
		t.Fatal("the link target was created")
	}

	f, err := createExclusive(filepath.Join(dir, "new.csv"))
	if err != nil {
		t.Fatal(err)
	}

	info, _ := f.Stat()
	_ = f.Close()

	if info.Mode().Perm() != 0o600 {
		t.Fatalf("mode %v", info.Mode().Perm())
	}
}
