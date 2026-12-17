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

package client

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateID(t *testing.T) {
	valid := []string{"abc", "policy.deny-writes", `Agent::"x"`, "github-mcp-server.list_commits", "a b", strings.Repeat("a", 256)}
	invalid := []string{"", ".", "..", "a/b", "a?b", "a#b", "a%2e", `a\b`, "a\x00b", "a\nb", "a\x1b[31m", strings.Repeat("a", 257)}

	for _, id := range valid {
		if err := ValidateID(id); err != nil {
			t.Errorf("ValidateID(%q) = %v, want nil", id, err)
		}
	}

	for _, id := range invalid {
		var idErr *IDError
		if err := ValidateID(id); !errors.As(err, &idErr) {
			t.Errorf("ValidateID(%q) = %v, want IDError", id, err)
		}
	}
}

func TestValidateUUID(t *testing.T) {
	if err := ValidateUUID("189177bd-018d-5e43-9b71-cf25e35af662"); err != nil {
		t.Errorf("valid UUID rejected: %v", err)
	}

	for _, bad := range []string{"not-a-uuid", "189177bd018d5e439b71cf25e35af662", "189177bd-018d-5e43-9b71-cf25e35af66"} {
		if err := ValidateUUID(bad); err == nil {
			t.Errorf("ValidateUUID(%q) accepted", bad)
		}
	}
}

func TestPathBuilder(t *testing.T) {
	got, err := NewPath("/gamma/organizations").ID("DEFAULT").Lit("environments").ID("DEFAULT").
		Lit("modules/authz", "entities").ID(`Agent::"a b"`).Query("page", "1").Query("kind", "").Build()
	if err != nil {
		t.Fatal(err)
	}

	want := "/gamma/organizations/DEFAULT/environments/DEFAULT/modules/authz/entities/Agent::%22a%20b%22?page=1"
	if got != want {
		t.Errorf("Build() = %q, want %q", got, want)
	}

	if _, err := NewPath("/x").ID("..").Lit("y").Build(); err == nil {
		t.Error("a dot-segment id must fail Build")
	}

	if _, err := NewPath("/x").UUID("nope").Build(); err == nil {
		t.Error("a non-UUID must fail UUID()")
	}
}

// TestValidatePrintableID: ids printed by -o id are safe to pipe into xargs
// or a shell word (SEC-09); ValidateID stays the looser path-segment check.
func TestValidatePrintableID(t *testing.T) {
	for _, ok := range []string{
		"11111111-2222-4333-8444-555555555555", "dr-e2e-abcd1234-1", "policy.x", "Type::id", "user@example.com", "a_b+c=d~e",
	} {
		if err := ValidatePrintableID(ok); err != nil {
			t.Errorf("ValidatePrintableID(%q) = %v, want nil", ok, err)
		}
	}

	for _, bad := range []string{
		"", "--context=prod", "-rf", "a b", "a'b", `a"b`, "x\u202ey", "x\u200by", "x\u2028y", "x\u2029y", "..;", "..", ".",
		"a\tb", "a/b", "$(x)", "a;b", "a|b", "a`b", "a\\b", "a*b",
	} {
		if ValidatePrintableID(bad) == nil {
			t.Errorf("ValidatePrintableID(%q) = nil, want an error", bad)
		}
	}
}
