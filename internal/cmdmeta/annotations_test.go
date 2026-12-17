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

package cmdmeta

import (
	"testing"

	"github.com/spf13/cobra"
)

func noop(*cobra.Command, []string) error { return nil }

func TestFlagMarkersReachDescribe(t *testing.T) {
	leaf := MarkWrite(&cobra.Command{Use: "set", RunE: noop}, DryRunClient)
	SecurityRelevant(leaf)
	UntrustedOutputFields(leaf, "description", "name")
	MarkStub(leaf)
	ExcludeFromRO(leaf)
	leaf.Annotations[KeyVerifiedOn] = "4.14.3"

	info := Describe(leaf, false)

	if !info.SecurityRelevant || !info.Stub || info.VerifiedOn != "4.14.3" {
		t.Errorf("info = %+v", info)
	}

	if len(info.UntrustedOutputFields) != 2 || info.UntrustedOutputFields[1] != "name" {
		t.Errorf("untrusted fields = %v", info.UntrustedOutputFields)
	}

	if !IsStub(leaf) || !IsExcludedFromRO(leaf) {
		t.Error("stub / exclude-from-ro marks are not reported")
	}

	plain := MarkRead(&cobra.Command{Use: "get", RunE: noop})
	if IsStub(plain) || IsExcludedFromRO(plain) || Describe(plain, true).SecurityRelevant {
		t.Error("an unmarked leaf reports a mark")
	}
}

func TestDescribeDefaultsWithoutAnnotations(t *testing.T) {
	house := &cobra.Command{Use: "list", RunE: noop}

	info := Describe(house, true)
	if info.Annotated || info.Tier != TierRead || info.MaxTier != TierRead || info.DryRun != DryRunNone {
		t.Errorf("house leaf info = %+v", info)
	}

	// An unknown verb fails safe to write (WP8R1-F6), base and max tier.
	if u := Describe(&cobra.Command{Use: "frobnicate", RunE: noop}, false); u.Tier != TierWrite || u.MaxTier != TierWrite {
		t.Errorf("unknown verb = %s/%s, want write/write", u.Tier, u.MaxTier)
	}

	if info.Args != "" || len(info.Requires) != 0 || len(info.Examples) != 0 {
		t.Errorf("house leaf lists = %+v", info)
	}
}

func TestLocalUnless(t *testing.T) {
	newLeaf := func() *cobra.Command {
		c := &cobra.Command{Use: "lint", RunE: noop}
		c.Flags().String("policy", "", "")
		c.Flags().Bool("all-deployed", false, "")

		return LocalUnless(c, "policy", "all-deployed")
	}

	if IsLocalRun(&cobra.Command{Use: "x"}) {
		t.Error("a leaf without LocalUnless runs locally")
	}

	local := newLeaf()
	if !IsLocalRun(local) {
		t.Error("no server flag set: want a local run")
	}

	for _, flag := range []string{"policy", "all-deployed"} {
		c := newLeaf()

		value := "p1"
		if flag == "all-deployed" {
			value = "true"
		}

		if err := c.Flags().Set(flag, value); err != nil {
			t.Fatal(err)
		}

		if IsLocalRun(c) {
			t.Errorf("--%s set: want a server run", flag)
		}
	}

	// An unknown flag name in the annotation is ignored, not a panic.
	odd := LocalUnless(&cobra.Command{Use: "y"}, "missing")
	if !IsLocalRun(odd) {
		t.Error("an unknown flag name must not force a server run")
	}
}

func TestPathSetAndRelPath(t *testing.T) {
	root := &cobra.Command{Use: "gctl"}
	ai := &cobra.Command{Use: "ai"}
	edge := &cobra.Command{Use: "edge"}
	edge.AddCommand(&cobra.Command{Use: "list", RunE: noop}, &cobra.Command{Use: "get <id>", RunE: noop})
	ai.AddCommand(edge, &cobra.Command{Use: "version", RunE: noop})
	root.AddCommand(ai)

	got := PathSet(root)

	want := []string{"ai edge list", "ai edge get", "ai version"}
	if len(got) != len(want) {
		t.Fatalf("PathSet = %v", got)
	}

	for _, p := range want {
		if !got[p] {
			t.Errorf("PathSet misses %q (%v)", p, got)
		}
	}

	if RelPath(root) != "" {
		t.Errorf("RelPath(root) = %q, want empty", RelPath(root))
	}
}

func TestHiddenIsInherited(t *testing.T) {
	root := &cobra.Command{Use: "gctl"}
	group := &cobra.Command{Use: "parked", Hidden: true}
	leaf := &cobra.Command{Use: "list", RunE: noop}
	group.AddCommand(leaf)
	root.AddCommand(group)

	if !Describe(leaf, false).Hidden {
		t.Error("a leaf below a hidden group must be reported hidden")
	}
}

func TestRequiredAndHiddenFlags(t *testing.T) {
	leaf := &cobra.Command{Use: "create", RunE: noop}
	leaf.Flags().String("name", "", "name")
	leaf.Flags().String("internal", "", "internal")

	if err := leaf.MarkFlagRequired("name"); err != nil {
		t.Fatal(err)
	}

	if err := leaf.Flags().MarkHidden("internal"); err != nil {
		t.Fatal(err)
	}

	info := Describe(leaf, false)
	if len(info.Flags) != 1 || info.Flags[0].Name != "name" || !info.Flags[0].Required {
		t.Errorf("flags = %+v (hidden flags must be dropped, required kept)", info.Flags)
	}
}

func TestGuessTier(t *testing.T) {
	cases := map[string]string{
		"create": TierWrite, "apply": TierWrite, "rotate": TierDangerous,
		"delete": TierDangerous, "list": TierRead, "inspect": TierRead,
		// Fail safe (WP8R1-F6): unknown and compound write verbs are never read.
		"change-type": TierWrite, "copy": TierWrite, "add-vhost": TierWrite, "set-default": TierWrite,
		"update-status": TierWrite, "assign": TierWrite, "lock": TierWrite, "send-registration": TierWrite,
		"reset-password": TierDangerous, "remove-vhost": TierDangerous, "revoke-all": TierDangerous,
		"clear-vhosts": TierDangerous, "frobnicate": TierWrite, "get-secret": TierWrite,
	}

	for verb, want := range cases {
		if got := GuessTier(verb); got != want {
			t.Errorf("GuessTier(%q) = %q, want %q", verb, got, want)
		}
	}
}
