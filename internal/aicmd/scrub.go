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

package aicmd

import (
	"io"

	"gravitee.io/gctl/internal/redact"
)

// MinScrubLength is the shortest value registered as a known secret; shorter
// values would scrub ordinary text.
const MinScrubLength = redact.MinKnownLength

// RegisterSecret adds a value gctl is about to send in a secret-keyed field
// (SEC-03). Every write to stdout and stderr is scrubbed against it, which
// covers server error bodies that echo the request, and server text in an
// error envelope is scrubbed of it before it is truncated (internal/clierr).
// The set itself lives in internal/redact.
func RegisterSecret(s string) {
	redact.RegisterKnown(s)
}

// ResetSecrets forgets every registered secret (tests only).
func ResetSecrets() {
	redact.ResetKnown()
}

// Scrub replaces every registered secret form in b with the mask.
func Scrub(b []byte) []byte {
	return redact.ScrubKnown(b)
}

// ScrubString is Scrub for strings.
func ScrubString(s string) string {
	return redact.ScrubKnownString(s)
}

type scrubWriter struct {
	w io.Writer
}

// NewScrubWriter wraps w so every write is scrubbed of known secrets. It is
// idempotent: wrapping a scrub writer returns it unchanged. Scrubbing is per
// Write call; gctl writes whole documents and whole lines.
func NewScrubWriter(w io.Writer) io.Writer {
	if _, ok := w.(*scrubWriter); ok {
		return w
	}

	return &scrubWriter{w: w}
}

// Unwrap returns the wrapped writer (printer.Unwrapper): the gctl-ro
// writer below stays reachable for printer.WriteSchema.
func (s *scrubWriter) Unwrap() io.Writer { return s.w }

// Write implements io.Writer.
func (s *scrubWriter) Write(p []byte) (int, error) {
	if _, err := s.w.Write(Scrub(p)); err != nil {
		return 0, err
	}

	return len(p), nil
}
