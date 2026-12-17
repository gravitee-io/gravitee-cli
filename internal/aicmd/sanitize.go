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

import "gravitee.io/gctl/internal/redact"

// Cell makes an untrusted server string safe for one table cell or one text
// line on stderr (SEC-10): escape sequences, controls and bidi characters are
// removed and line breaks become "⏎". JSON and YAML output need no cell
// sanitising: their encoders escape control characters.
func Cell(s string) string {
	return redact.Sanitize(s)
}
