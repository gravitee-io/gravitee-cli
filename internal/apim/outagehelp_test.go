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

package apim

import (
	"strings"
	"testing"
)

// Outage and resync behaviour is stated in the gateway and
// instance help, with the commands that show convergence.
func TestOutageHelpNamesEachCaseAndTheConvergenceCommands(t *testing.T) {
	for _, want := range []string{"keep serving", "first", "successful sync", "stale", "404", "rate-limit",
		"apim instance list", "gateway list --api", "--wait-gateways"} {
		if !strings.Contains(OutageHelp, want) {
			t.Errorf("OutageHelp lacks %q", want)
		}
	}

	for _, line := range strings.Split(OutageHelp, "\n") {
		if len(line) > 80 {
			t.Errorf("line over 80 columns: %q", line)
		}
	}
}
