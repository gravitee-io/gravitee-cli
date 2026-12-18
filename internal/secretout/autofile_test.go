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

package secretout

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestCreateAutoFile: a new 0600 file in ~/.gctl/secrets named after what
// and id; a secrets directory others can read is refused.
func TestCreateAutoFile(t *testing.T) {
	home := t.TempDir()
	t.Setenv("HOME", home)

	f, path, err := CreateAutoFile("the output", "apim api/get")
	if err != nil {
		t.Fatal(err)
	}

	_ = f.Close()

	info, err := os.Stat(path)
	if err != nil || info.Mode().Perm() != 0o600 || filepath.Dir(path) != filepath.Join(home, ".gctl", "secrets") ||
		!strings.HasPrefix(filepath.Base(path), "output-apim-api-get-") || !strings.HasSuffix(path, ".secret") {
		t.Fatalf("path %q, %v", path, err)
	}

	if err := os.Chmod(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}

	if _, _, err := CreateAutoFile("the output", "x"); err == nil {
		t.Error("a secrets directory others can read must be refused")
	}
}
