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

//go:build e2e_gamma

package aie2e

import "testing"

// A create that answers 200 (a user) is this run's when one of the
// collection's own identity pointers holds the run prefix; a 200 that echoes
// a pre-existing object is not (integration round 1: P11.5/P11.7 users).
func TestAnswerNamesThisRunUsesTheCollectionPointers(t *testing.T) {
	user := []byte(`{"id":"u1","firstname":"dr-e2e-abcd1234-u","email":"dr-e2e-abcd1234-u@example.com"}`)
	foreign := []byte(`{"id":"u2","firstname":"someone","email":"someone@example.com"}`)
	pointers := []string{"/firstname", "/email"}

	if !answerNamesThisRun(user, "abcd1234", pointers) {
		t.Error("a user named with this run's prefix is not recognised")
	}

	if answerNamesThisRun(user, "abcd1234", nil) {
		t.Error("without the collection pointers a user answer cannot be this run's (fields /name, /hrid only)")
	}

	if answerNamesThisRun(user, "ffffffff", pointers) {
		t.Error("another run's prefix counted")
	}

	if answerNamesThisRun(foreign, "abcd1234", pointers) {
		t.Error("a pre-existing user counted as this run's")
	}
}
