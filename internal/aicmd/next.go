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

import "strings"

// invocation is the binary name and the arguments of this run, set once by
// the root (SetInvocation). Empty, plans carry no next command.
var invocation []string

// SetInvocation records the binary name and arguments of this run.
func SetInvocation(binary string, args []string) {
	invocation = append([]string{binary}, args...)
}

// NextCommand is this run's command line without --dry-run and without a
// --confirm value, plus extra (already split), shell-quoted: the command an
// agent runs next. "" when the root did not record the run.
func NextCommand(extra ...string) string {
	if len(invocation) == 0 {
		return ""
	}

	out := []string{invocation[0]}

	for i := 1; i < len(invocation); i++ {
		a := invocation[i]

		switch {
		case a == "--dry-run" || a == "--dry-run=true" || strings.HasPrefix(a, "--confirm="):
			continue
		case a == "--confirm":
			i++

			continue
		}

		out = append(out, ShellQuote(a))
	}

	for _, e := range extra {
		out = append(out, ShellQuote(e))
	}

	return strings.Join(out, " ")
}

// ShellQuote quotes s for a POSIX shell unless it is made only of characters
// that need no quoting.
func ShellQuote(s string) string {
	if s != "" && strings.IndexFunc(s, func(r rune) bool {
		return (r < 'a' || r > 'z') && (r < 'A' || r > 'Z') && (r < '0' || r > '9') && !strings.ContainsRune("-_./:=@,+%", r)
	}) < 0 {
		return s
	}

	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}
