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

package domain

import (
	"os"
	"testing"
)

// TestMain points HOME at a temporary directory: a command that gets a
// one-time secret writes it to ~/.gctl/secrets when no --secret-file is
// given (FB-13, FB-28), and no test may write there.
func TestMain(m *testing.M) {
	home, err := os.MkdirTemp("", "gctl-test-home-")
	if err != nil {
		panic(err)
	}

	_ = os.Setenv("HOME", home)

	code := m.Run()

	_ = os.RemoveAll(home)

	os.Exit(code)
}
