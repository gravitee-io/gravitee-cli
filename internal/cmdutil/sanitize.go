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

package cmdutil

import (
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/redact"
)

// SafeColumns wraps every column so its cell is sanitised: escape
// sequences, control and bidi characters are removed and line breaks shown
// as one marker, so a server string can never move the cursor, write the
// clipboard (OSC 52) or inject a fake "Hint:" line into a table (SEC-10).
// JSON and YAML output need none of it: their encoders escape controls.
func SafeColumns(cols []printer.Column) []printer.Column {
	out := make([]printer.Column, len(cols))

	for i, c := range cols {
		value := c.Value
		out[i] = c
		out[i].Value = func(item any) string { return redact.Sanitize(value(item)) }
	}

	return out
}

// Safe sanitises one untrusted server string for a text line (SEC-10).
func Safe(s string) string {
	return redact.Sanitize(s)
}
