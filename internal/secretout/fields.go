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
	"bytes"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/redact"
)

// One rule for secrets in output. A command that gets
// a secret back from the server (an API key, a client secret) never prints
// it, in any -o format and in either binary:
//
//   - MaskPaths/MaskValue replace the value with redact.Mask in the document
//     the command prints, and return it as a Secret (registered with the
//     known-secrets scrubber, so an echo in an error is masked too);
//   - the value leaves the process only through --secret-file (Deliver: a
//     new 0600 file, O_EXCL, never printed);
//   - a secret the server shows only once (a new client secret, a newly
//     minted key) is written to a new 0600 file under ~/.gctl/secrets when
//     no --secret-file is given, and the path is printed, so it is never
//     lost;
//   - the command declares the masked paths (cmdmeta.SecretOutputFields),
//     which `gctl commands --json` lists as {path, secret: true}.

// FlagName is the flag every secret-returning command uses.
const FlagName = "secret-file"

// AddFileFlag registers --secret-file on cmd. what names the secret ("the
// client secret").
func AddFileFlag(cmd *cobra.Command, path *string, what string) {
	cmd.Flags().StringVar(path, FlagName, "",
		"Write "+what+" to this new file (mode 0600, never printed; an existing path or a symbolic link is refused)")
}

// CheckPath refuses a --secret-file path before any request: an existing
// path, a symbolic link, a non-regular file or a missing directory.
func CheckPath(path string) error {
	if path == "" {
		return nil
	}

	if err := prepare(path, false); err != nil {
		return err
	}

	if info, err := os.Stat(filepath.Dir(filepath.Clean(path))); err != nil || !info.IsDir() {
		return clierr.Usage("the directory of --%s %q does not exist", FlagName, clierr.Sanitize(path))
	}

	return nil
}

// MaskPaths masks the string values at paths in the JSON document data (see
// MaskValue for the path syntax) and returns the masked document and the
// values found. A body that is not JSON is returned unchanged. The result is
// a json.RawMessage, so a printer renders it as JSON, not as base64 bytes.
func MaskPaths(data []byte, paths ...string) (json.RawMessage, []Secret) {
	dec := json.NewDecoder(bytes.NewReader(data))
	dec.UseNumber()

	var v any
	if err := dec.Decode(&v); err != nil {
		return json.RawMessage(data), nil
	}

	v, found := MaskValue(v, paths...)
	if len(found) == 0 {
		return json.RawMessage(data), nil
	}

	out, err := json.Marshal(v)
	if err != nil {
		return json.RawMessage(`"` + redact.Mask + `"`), found
	}

	return out, found
}

// MaskValue masks the string values at paths in a decoded JSON value (in
// place) and returns it with the values found, without duplicates, in path
// order. A path is dot-separated keys; "name[]" walks every element of the
// array "name"; a leading "[]" walks a top-level array: "key",
// "data[].key", "settings.oauth.clientSecret", "secrets[].secret". A
// missing path, an empty value, a mask and a value that is not a string are
// skipped.
func MaskValue(v any, paths ...string) (any, []Secret) {
	var (
		found []Secret
		seen  = map[string]bool{}
	)

	for _, p := range paths {
		v = maskAt(v, strings.Split(p, "."), func(s string) {
			if !seen[s] {
				seen[s] = true
				found = append(found, New(s))
			}
		})
	}

	return v, found
}

func maskAt(v any, parts []string, add func(string)) any {
	if len(parts) == 0 {
		s, ok := v.(string)
		if !ok || s == "" || redact.ContainsMask(s) {
			return v
		}

		add(s)

		return redact.Mask
	}

	key, each := strings.CutSuffix(parts[0], "[]")

	if key == "" && each {
		return maskEach(v, parts[1:], add)
	}

	m, ok := v.(map[string]any)
	if !ok {
		return v
	}

	child, ok := m[key]
	if !ok {
		return v
	}

	if each {
		m[key] = maskEach(child, parts[1:], add)
	} else {
		m[key] = maskAt(child, parts[1:], add)
	}

	return m
}

func maskEach(v any, rest []string, add func(string)) any {
	list, ok := v.([]any)
	if !ok {
		return v
	}

	for i := range list {
		list[i] = maskAt(list[i], rest, add)
	}

	return list
}

// Delivery says where a command's secret goes.
type Delivery struct {
	// Path is --secret-file ("" when not given).
	Path string
	// What names the secret in notes ("the client secret").
	What string
	// ID names the object it belongs to, for the automatic file name.
	ID string
	// Hint says how to get the secret when it is masked and not written
	// ("write it to a file with 'gctl ai subscription key reveal …'").
	Hint string
	// Once is set when the server shows the secret only this time: without
	// --secret-file it is written to an automatic file (AutoDir).
	Once bool
}

// Deliver writes the secrets found in a response to --secret-file, or for a
// one-time secret to an automatic file, and says on errOut where they went.
// With neither, it prints d.Hint. Several distinct values are written one per
// line. It returns the path written ("" when none).
func Deliver(errOut io.Writer, found []Secret, d Delivery) (string, error) {
	if len(found) == 0 {
		return "", nil
	}

	values := make([]string, 0, len(found))
	for _, s := range found {
		values = append(values, s.UnsafeValue())
	}

	all := New(strings.Join(values, "\n"))
	path := d.Path

	switch {
	case path != "":
		if _, err := all.WriteFile(path, false); err != nil {
			return "", err
		}
	case d.Once:
		p, err := writeAuto(all, d.What, d.ID)
		if err != nil {
			return "", clierr.New(clierr.CodeError, "%s was not printed and could not be written to a file: %s", d.What,
				clierr.Classify(err).Message).WithHint("the server shows it only once: rotate it and pass --" + FlagName + " <path>")
		}

		path = p
	default:
		if d.Hint != "" {
			_, _ = fmt.Fprintf(errOut, "Note: %s is masked (%s). %s\n", d.What, redact.Mask, d.Hint)
		}

		return "", nil
	}

	_, _ = fmt.Fprintf(errOut, "Note: %s was written to %s (mode 0600); it is never printed.\n", d.What, clierr.Sanitize(path))

	return path, nil
}

// AutoDir is where one-time secrets go without --secret-file:
// ~/.gctl/secrets (mode 0700).
func AutoDir() (string, error) {
	home, err := os.UserHomeDir()
	if err != nil {
		return "", clierr.Usage("cannot find the home directory")
	}

	return filepath.Join(home, ".gctl", "secrets"), nil
}

var unsafeName = regexp.MustCompile(`[^A-Za-z0-9._-]+`)

// writeAuto writes s to a new file in AutoDir named after what and id.
func writeAuto(s Secret, what, id string) (string, error) {
	path, err := autoPath(what, id)
	if err != nil {
		return "", err
	}

	if _, err := s.WriteFile(path, false); err != nil {
		return "", err
	}

	return path, nil
}

// CreateAutoFile creates a new file with mode 0600 in AutoDir, named after
// what and id like the one-time secret files, for output that holds
// secrets (gctl --show-secrets under GCTL_AGENT). The caller writes to it
// and closes it; it never prints what it writes.
func CreateAutoFile(what, id string) (*os.File, string, error) {
	path, err := autoPath(what, id)
	if err != nil {
		return nil, "", err
	}

	f, err := createExclusive(path)
	if err != nil {
		return nil, "", clierr.Usage("cannot create %q: %s", clierr.Sanitize(path), reason(err))
	}

	return f, path, nil
}

// autoPath is a new file name in AutoDir (created with mode 0700 when
// missing, refused when others can read it) named after what and id.
func autoPath(what, id string) (string, error) {
	dir, err := AutoDir()
	if err != nil {
		return "", err
	}

	if err := os.MkdirAll(dir, 0o700); err != nil {
		return "", clierr.Usage("cannot create %q: %s", dir, reason(err))
	}

	if info, err := os.Lstat(dir); err != nil || !info.IsDir() || info.Mode().Perm()&0o077 != 0 {
		return "", clierr.Usage("%q must be a directory only you can read (mode 0700)", dir)
	}

	var rnd [4]byte

	_, _ = rand.Read(rnd[:])

	name := strings.Trim(unsafeName.ReplaceAllString(strings.TrimPrefix(what, "the ")+"-"+id, "-"), "-.")
	if len(name) > 80 {
		name = name[:80]
	}

	return filepath.Join(dir, fmt.Sprintf("%s-%s-%s.secret", name, time.Now().UTC().Format("20060102T150405Z"), hex.EncodeToString(rnd[:]))), nil
}
