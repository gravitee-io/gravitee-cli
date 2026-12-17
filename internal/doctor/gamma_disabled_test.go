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

package doctor

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/gamma"
)

// FB-02: no Gamma module -> one AI-MOD-001 finding "installed but disabled".
func TestModulesGammaDisabled(t *testing.T) {
	f := healthy()
	f.CapabilitiesFunc = func() (*gamma.Capabilities, error) {
		return &gamma.Capabilities{Modules: map[string]string{"platform": "4.14.3"}}, nil
	}

	fs := findings(run(t, f, Options{Only: []string{"AI-MOD-001"}}), "AI-MOD-001")
	if len(fs) != 1 || fs[0].Status != StatusFail || !strings.Contains(fs[0].Message, "installed but disabled") ||
		!strings.Contains(fs[0].Message, "gravitee_gamma_enabled=true") {
		t.Fatalf("findings = %+v", fs)
	}
}
