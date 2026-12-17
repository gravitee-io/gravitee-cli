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

package instance

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/testutil"
)

func TestInstanceHelpCarriesTheOutageNotes(t *testing.T) {
	cmd := NewInstanceCmd(testutil.NewFactory(&testutil.NoOpClient).Factory)
	if !strings.Contains(cmd.Long, apim.OutageHelp) {
		t.Error("apim instance --help lacks the outage notes")
	}

	for _, c := range cmd.Commands() {
		if c.Name() == "list" && !strings.Contains(c.Long, apim.OutageHelp) {
			t.Error("apim instance list --help lacks the outage notes")
		}
	}
}
