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

package auth

import (
	"context"
	"testing"

	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

// MintPAT (used by 'gctl login am --user') logs in, finds the user and mints
// the token; bad credentials are an error.
func TestMintPATForLogin(t *testing.T) {
	srv := fakeAM(t)
	defer srv.Close()

	token, err := MintPAT(context.Background(), srv.URL, "DEFAULT", "admin", "synthetic-pw", "gctl")
	if err != nil || token != "gioat_abc123" {
		t.Fatalf("%q %v", token, err)
	}

	if _, err := MintPAT(context.Background(), srv.URL, "DEFAULT", "admin", "wrong", "gctl"); err == nil {
		t.Fatal("bad credentials minted a token")
	}
}

func TestAuthGroupAndEffectiveContext(t *testing.T) {
	f := &factory.Factory{}

	cmd := NewAuthCmd(f)
	if !cmd.Hidden || len(cmd.Commands()) != 1 || cmd.Commands()[0].Name() != "bootstrap" {
		t.Fatal("am auth must be a hidden group with bootstrap")
	}

	for _, c := range []struct {
		name, current, want string
	}{{"My Ctx", "", "my-ctx"}, {"", "cur", "cur"}, {"", "", "default"}} {
		f.Config = &config.Config{Current: c.current}

		if got := (&bootstrapOptions{factory: f, contextName: c.name}).effectiveContext(); got != c.want {
			t.Errorf("effectiveContext(%q, %q) = %q", c.name, c.current, got)
		}
	}
}
