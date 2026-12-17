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

package authz

import (
	"io"
	"time"
)

// SetTerminal makes readTokenStdin see a terminal that yields secret, and
// returns the restore function.
func SetTerminal(secret string) func() {
	prevTerm, prevRead := stdinTerminal, readPassword
	stdinTerminal = func(io.Reader) (int, bool) { return 0, true }
	readPassword = func(int) ([]byte, error) { return []byte(secret), nil }

	return func() { stdinTerminal, readPassword = prevTerm, prevRead }
}

// SameEntity exposes the unchanged test of import and bulk upsert.
var SameEntity = sameEntity

// FastPoll shortens the --wait poll interval and returns the restore
// function.
func FastPoll() func() {
	prev := pollInterval
	pollInterval = time.Millisecond

	return func() { pollInterval = prev }
}
