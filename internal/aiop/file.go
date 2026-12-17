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
	"errors"
	"os"

	"gravitee.io/gctl/internal/clierr"
)

// WriteNewFile writes data to a new file at path with mode 0600, like
// secretout.WriteFile: an existing path needs force, a symbolic link or a
// non-regular file is always refused, and the file is created with O_EXCL.
// It is for bulk exports that hold personal data (07 P1b-10).
func WriteNewFile(path string, data []byte, force bool) (int, error) {
	if path == "" {
		return 0, clierr.Usage("an output file is required").WithHint("pass -f <path>")
	}

	info, err := os.Lstat(path)

	switch {
	case errors.Is(err, os.ErrNotExist):
	case err != nil:
		return 0, clierr.Usage("cannot use %q", clierr.Sanitize(path))
	case info.Mode()&os.ModeSymlink != 0:
		return 0, clierr.Usage("refusing to write through the symbolic link %q", clierr.Sanitize(path))
	case !info.Mode().IsRegular():
		return 0, clierr.Usage("refusing to write to %q: not a regular file", clierr.Sanitize(path))
	case !force:
		return 0, clierr.Usage("%q already exists", clierr.Sanitize(path)).WithHint("choose a new path, or pass --force")
	default:
		if rerr := os.Remove(path); rerr != nil {
			return 0, clierr.Usage("cannot replace %q", clierr.Sanitize(path))
		}
	}

	f, err := createExclusive(path)
	if err != nil {
		return 0, clierr.Usage("cannot create %q", clierr.Sanitize(path))
	}

	n, werr := f.Write(data)
	cerr := f.Close()

	if werr != nil || cerr != nil {
		_ = os.Remove(path)

		return 0, clierr.New(clierr.CodeError, "failed to write %q", clierr.Sanitize(path))
	}

	return n, nil
}

// createExclusive creates a new file with mode 0600. O_EXCL makes the call
// fail when the path exists, also as a (dangling) symbolic link, so a file
// planted after the Lstat check is never opened or truncated.
func createExclusive(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user names the output file
}
