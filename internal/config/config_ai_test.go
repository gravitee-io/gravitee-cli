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

package config

import (
	"path/filepath"
	"testing"
)

func TestAdditiveAIFieldsRoundTripAndResolve(t *testing.T) {
	path := filepath.Join(t.TempDir(), "config.yaml")

	cfg := &Config{Current: "prod", Contexts: map[string]*Context{
		"prod": {APIM: &ProductConfig{URL: "https://apim.example.com", Token: "t"}, Protected: true},
		"lab":  {APIM: &ProductConfig{URL: "http://lab.example.com", Token: "t"}, AllowInsecureHTTP: true},
		"old":  {APIM: &ProductConfig{URL: "https://old.example.com", Token: "t"}},
	}}

	if err := cfg.SaveTo(path); err != nil {
		t.Fatal(err)
	}

	loaded, err := LoadFrom(path)
	if err != nil {
		t.Fatal(err)
	}

	for name, want := range map[string][2]bool{"prod": {true, false}, "lab": {false, true}, "old": {false, false}} {
		r, err := loaded.Resolve(Overrides{Context: name}, "apim")
		if err != nil {
			t.Fatal(err)
		}

		if r.Protected != want[0] || r.AllowInsecureHTTP != want[1] {
			t.Errorf("%s: protected=%v allowInsecureHTTP=%v, want %v", name, r.Protected, r.AllowInsecureHTTP, want)
		}
	}
}
