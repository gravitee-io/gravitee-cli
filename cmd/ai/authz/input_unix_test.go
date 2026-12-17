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

//go:build unix

package authz_test

import (
	"path/filepath"
	"syscall"
	"testing"

	"gravitee.io/gctl/internal/clierr"
)

// Review SR-WP2-09: -f and --text-file read only regular files, through
// the 10 MiB cap; a FIFO (or a device such as /dev/zero) is refused before
// it is read, so it can neither block nor exhaust memory.
func TestInputFilesMustBeRegular(t *testing.T) {
	fifo := filepath.Join(t.TempDir(), "pipe")
	if err := syscall.Mkfifo(fifo, 0o600); err != nil {
		t.Skip("mkfifo:", err)
	}

	fk := newFake(t, nil)

	for _, args := range [][]string{
		{"authz", "lint", fifo},
		{"authz", "entity", "update", "e1", "-f", fifo},
		{"authz", "policy", "validate", "--text-file", "/dev/zero"},
	} {
		if r := run(t, fk, args...); r.code() != clierr.CodeUsage || len(r.calls()) != 0 {
			t.Errorf("%v: %v %v", args[1:3], r.err, r.calls())
		}
	}
}
