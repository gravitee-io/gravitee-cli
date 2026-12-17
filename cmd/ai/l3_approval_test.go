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

package ai

import (
	"os"
	"path/filepath"
	"strconv"
)

// L3 canary cases of `ai approval`.
func init() {
	aim := func(s string) string { return gammaRE("modules/aim/" + s) }
	export := filepath.Join(os.TempDir(), "gctl-l3-approval-export-"+strconv.Itoa(os.Getpid())+".json")

	cases := map[string]l3Case{
		"ai approval list":                      {routes: map[string]string{aim("approvals"): observeList()}},
		"ai approval get":                       {routes: map[string]string{aim("approvals/[^/?]+"): observeObj}, args: []string{"ap1"}},
		"ai approval export":                    {routes: map[string]string{aim("approvals/_export"): observeArray()}, args: []string{"-f", export, "--force"}},
		"ai approval rule list":                 {routes: map[string]string{aim("approval-rules"): observeList()}},
		"ai approval rule get":                  {routes: map[string]string{aim("approval-rules/[^/?]+"): observeObj}, args: []string{"r1"}},
		"ai approval rule info":                 {routes: map[string]string{aim("approval-rules/_catalog-tools"): observeList()}, args: []string{"--catalog-tools"}},
		"ai approval notification list":         {routes: map[string]string{aim("approval-notifications"): observeList()}},
		"ai approval notification get":          {routes: map[string]string{aim("approval-notifications/[^/?]+"): observeObj}, args: []string{"n1"}},
		"ai approval notification capabilities": {routes: map[string]string{aim("approval-notifications/_capabilities"): observeObj}},
	}

	for path, c := range cases {
		l3Cases[path] = c
	}
}
