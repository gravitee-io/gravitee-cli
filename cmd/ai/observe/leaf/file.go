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
	"errors"
	"io/fs"
	"os"
	"path/filepath"

	"gravitee.io/gctl/internal/clierr"
)

// CheckOutput refuses an output path before any request: none given, "-",
// a symbolic link, a non-regular file, or an existing file without force.
func CheckOutput(path string, force bool) error {
	if path == "" || path == "-" {
		return clierr.Usage("an output file is required: pass -f <file> (stdout is not allowed for exports)")
	}

	info, err := os.Lstat(path)

	switch {
	case errors.Is(err, fs.ErrNotExist):
		return nil
	case err != nil:
		return clierr.Usage("cannot inspect the output file")
	case info.Mode()&fs.ModeSymlink != 0:
		return clierr.Usage("refusing to write through a symbolic link")
	case !force:
		return clierr.Usage("the output file exists").WithHint("choose another file or pass --force to overwrite it")
	case !info.Mode().IsRegular():
		return clierr.Usage("the output path is not a regular file")
	}

	return nil
}

// WriteFile writes an export to a new file: mode 0600, never through a
// symbolic link, and never over an existing file unless force is set. With
// force the data goes to a new 0600 file in the same folder that is then
// renamed over the target, so an overwritten file never keeps a wider mode.
func WriteFile(path string, data []byte, force bool) (int, error) {
	if err := CheckOutput(path, force); err != nil {
		return 0, err
	}

	if force {
		return replaceFile(path, data)
	}

	fh, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL|noFollow, 0o600) //nolint:gosec // the user names the output file
	if err != nil {
		return 0, clierr.Usage("cannot create the output file")
	}

	n, err := fh.Write(data)
	if cerr := fh.Close(); err == nil {
		err = cerr
	}

	if err != nil {
		return n, clierr.New(clierr.CodeError, "failed to write the output file")
	}

	return n, nil
}

func replaceFile(path string, data []byte) (int, error) {
	fh, err := os.CreateTemp(filepath.Dir(path), ".gctl-export-*")
	if err != nil {
		return 0, clierr.Usage("cannot create the output file")
	}

	tmp := fh.Name()
	defer os.Remove(tmp) //nolint:errcheck // gone after a successful rename

	n, err := fh.Write(data)
	if err == nil {
		err = fh.Chmod(0o600)
	}

	if cerr := fh.Close(); err == nil {
		err = cerr
	}

	if err == nil {
		err = os.Rename(tmp, path)
	}

	if err != nil {
		return n, clierr.New(clierr.CodeError, "failed to write the output file")
	}

	return n, nil
}
