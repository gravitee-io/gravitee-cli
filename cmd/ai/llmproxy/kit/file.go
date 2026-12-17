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

package kit

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
)

// WriteNewFile writes data to a new file with mode 0600 (07 P1b-6 rules):
// an existing path is refused unless force, a symlink or a non-regular file
// always. It returns the bytes written.
func WriteNewFile(path string, data []byte, force bool) (int, error) {
	if path == "" {
		return 0, errors.New("no output file given")
	}

	info, err := os.Lstat(path)

	switch {
	case err == nil && info.Mode()&fs.ModeSymlink != 0:
		return 0, errors.New("refusing to write through a symlink")
	case err == nil && !info.Mode().IsRegular():
		return 0, errors.New("refusing to write over a non-regular file")
	case err == nil && !force:
		return 0, errors.New("the output file already exists (use --force to overwrite)")
	case err == nil:
		if rerr := os.Remove(path); rerr != nil {
			return 0, fmt.Errorf("failed to replace the existing file: %w", rerr)
		}
	case !errors.Is(err, fs.ErrNotExist):
		return 0, fmt.Errorf("failed to inspect the output path: %w", err)
	}

	fh, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user's own output file
	if err != nil {
		return 0, fmt.Errorf("failed to create the output file: %w", err)
	}

	n, werr := fh.Write(data)
	cerr := fh.Close()

	if werr != nil {
		return n, fmt.Errorf("failed to write the output file: %w", werr)
	}

	if cerr != nil {
		return n, fmt.Errorf("failed to close the output file: %w", cerr)
	}

	return n, nil
}
