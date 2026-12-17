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

// Package secretout carries secret values that gctl must hand to the user
// without ever printing them (07 P1b-5, P1b-6). A Secret never renders its
// value: fmt, JSON, YAML and text encodings all give "[secret]". The value
// leaves the process only through WriteFile (a new 0600 file) or as a request
// body field (UnsafeValue). Every Secret is registered with the SEC-03
// known-secrets scrubber when it is made, so a server error that echoes it, or
// a printer that receives it by mistake, writes the mask instead.
package secretout

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// Placeholder is what every encoding of a Secret prints.
const Placeholder = "[secret]"

// MaxStdinBytes caps a secret read from stdin.
const MaxStdinBytes = 64 << 10

// Secret holds a secret value. The zero value is empty.
type Secret struct {
	value string
}

// New wraps v and registers it with the known-secrets scrubber.
func New(v string) Secret {
	redact.RegisterKnown(v)

	return Secret{value: v}
}

// IsZero reports whether the secret is empty.
func (s Secret) IsZero() bool { return s.value == "" }

// Len is the length of the value in bytes (safe to print).
func (s Secret) Len() int { return len(s.value) }

// String implements fmt.Stringer.
func (Secret) String() string { return Placeholder }

// GoString implements fmt.GoStringer (%#v).
func (Secret) GoString() string { return Placeholder }

// Format implements fmt.Formatter, so every verb prints the placeholder.
func (Secret) Format(f fmt.State, _ rune) { _, _ = io.WriteString(f, Placeholder) }

// MarshalJSON implements json.Marshaler (and so the YAML printer, which
// encodes through JSON).
func (Secret) MarshalJSON() ([]byte, error) { return []byte(`"` + Placeholder + `"`), nil }

// MarshalText implements encoding.TextMarshaler.
func (Secret) MarshalText() ([]byte, error) { return []byte(Placeholder), nil }

// UnsafeValue returns the plaintext. Use it only to put the value into a
// request body; never pass it to a printer, a log or an error.
func (s Secret) UnsafeValue() string { return s.value }

// WriteFile writes the value and a newline to a new file at path with mode
// 0600 and returns the number of bytes written. An existing path is refused
// unless force is set; a symbolic link is always refused, also with force, and
// so is any path that is not a regular file. The file is created with O_EXCL,
// so a link planted between the check and the create fails the call.
func (s Secret) WriteFile(path string, force bool) (int, error) {
	if path == "" {
		return 0, clierr.Usage("an output file is required").WithHint("pass -f <path>")
	}

	if s.IsZero() {
		return 0, clierr.Invalid("there is no secret value to write")
	}

	if err := prepare(path, force); err != nil {
		return 0, err
	}

	f, err := createExclusive(path)
	if err != nil {
		return 0, clierr.Usage("cannot create %q: %s", clierr.Sanitize(path), reason(err)).
			WithHint("choose a new path, or pass --force to replace a regular file")
	}

	n, werr := f.WriteString(s.value + "\n")
	cerr := f.Close()

	if werr != nil || cerr != nil {
		_ = os.Remove(path)

		return 0, clierr.New(clierr.CodeError, "failed to write %q", clierr.Sanitize(path))
	}

	return n, nil
}

// prepare refuses links and non-regular files and removes an existing
// regular file when force is set.
func prepare(path string, force bool) error {
	info, err := os.Lstat(path)

	switch {
	case errors.Is(err, os.ErrNotExist):
		return nil
	case err != nil:
		return clierr.Usage("cannot use %q: %s", clierr.Sanitize(path), reason(err))
	case info.Mode()&os.ModeSymlink != 0:
		return clierr.Usage("refusing to write a secret through the symbolic link %q", clierr.Sanitize(path)).
			WithHint("pass the real path of a new file")
	case !info.Mode().IsRegular():
		return clierr.Usage("refusing to write a secret to %q: not a regular file", clierr.Sanitize(path))
	case !force:
		return clierr.Usage("%q already exists", clierr.Sanitize(path)).
			WithHint("choose a new path, or pass --force to replace it")
	}

	if err := os.Remove(path); err != nil {
		return clierr.Usage("cannot replace %q: %s", clierr.Sanitize(path), reason(err))
	}

	return nil
}

func reason(err error) string {
	var pe *os.PathError
	if errors.As(err, &pe) {
		return pe.Err.Error()
	}

	return "unexpected error"
}

// ReadStdin reads one secret from the command's stdin: everything up to EOF,
// without the trailing newline (and carriage return). An empty value or more
// than MaxStdinBytes is a usage error. The value is registered with the
// known-secrets scrubber before it is returned, so before any HTTP call.
func ReadStdin(cmd *cobra.Command) (Secret, error) {
	r := bufio.NewReader(io.LimitReader(cmd.InOrStdin(), MaxStdinBytes+1))

	data, err := io.ReadAll(r)
	if err != nil {
		return Secret{}, clierr.Usage("failed to read the secret from stdin")
	}

	if len(data) > MaxStdinBytes {
		return Secret{}, clierr.Usage("the secret on stdin is longer than %d bytes", MaxStdinBytes)
	}

	v := strings.TrimRight(string(data), "\r\n")
	if v == "" {
		return Secret{}, clierr.Usage("no secret on stdin").WithHint("pipe the value in, e.g. from a password manager")
	}

	return New(v), nil
}

// createExclusive creates a new file with mode 0600. O_EXCL makes the call
// fail when the path exists, also as a (dangling) symbolic link, so a file
// planted after the Lstat check is never opened or truncated.
func createExclusive(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user names the output file
}
