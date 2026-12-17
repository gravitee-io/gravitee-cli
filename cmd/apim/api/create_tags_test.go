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

package api

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/testutil"
)

const (
	shardTagsQ = "GET /management/organizations/DEFAULT/configuration/tags"
	shardTags  = `[{"id":"t-aws","key":"aws","name":"AWS"},{"id":"t-onprem","key":"onprem","name":"On prem"}]`
)

func createdTags(t *testing.T, r *routeFake) []any {
	t.Helper()

	var body map[string]any
	if err := json.Unmarshal(r.bodies[createP], &body); err != nil {
		t.Fatalf("create body %s", r.bodies[createP])
	}

	tags, _ := body["tags"].([]any)

	return tags
}

// --tag on the flag form sends the tag keys (an id is mapped to
// its key) and warns when no running gateway would deploy the new API.
func TestCreateWithTagSendsKeysAndWarnsWhenNoGatewayServesIt(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{
		shardTagsQ: ok(shardTags),
		verifyP:    ok(`{"ok":true}`),
		createP:    ok(`{"id":"api-9","name":"weather","state":"STOPPED","tags":["onprem"]}`),
		instancesQ: ok(gwPage(0)),
	}, "json")

	if err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--tag", "t-onprem", "--tag", "onprem")...); err != nil {
		t.Fatal(err)
	}

	if tags := createdTags(t, r); len(tags) != 1 || tags[0] != "onprem" {
		t.Fatalf("tags sent %v", tags)
	}

	if e := stderrOf(tc); !strings.Contains(e, "Warning: no running gateway deploys this API: its sharding tags are [onprem]") {
		t.Fatalf("stderr %q", e)
	}

	// A gateway that serves it: no warning.
	tc, _ = newTC(t, map[string][]reply{
		shardTagsQ: ok(shardTags), verifyP: ok(`{"ok":true}`),
		createP:    ok(`{"id":"api-9","tags":["aws"]}`),
		instancesQ: ok(gwPage(0)),
	}, "table")

	if err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--tag", "aws")...); err != nil || strings.Contains(stderrOf(tc), "Warning") {
		t.Fatalf("err %v, stderr %q", err, stderrOf(tc))
	}
}

func TestCreateWithUnknownTagWritesNothing(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{shardTagsQ: ok(shardTags)}, "json")

	err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--tag", "eu-west")...)
	if exitCode(err) != 5 || len(r.mutating()) != 0 {
		t.Fatalf("exit %d, mutating %v", exitCode(err), r.mutating())
	}

	file := filepath.Join(t.TempDir(), "api.json")
	_ = os.WriteFile(file, []byte(`{"name":"w"}`), 0o600)

	tc, r = newTC(t, map[string][]reply{shardTagsQ: ok(shardTags)}, "json")
	if err := testutil.Execute(newCreateCmd(tc.Factory), "-f", file, "--tag", "eu-west"); exitCode(err) != 5 || len(r.mutating()) != 0 {
		t.Fatalf("-f: exit %d, mutating %v", exitCode(err), r.mutating())
	}
}

func TestCreateFromFileWithTag(t *testing.T) {
	dir := t.TempDir()
	file := filepath.Join(dir, "api.json")
	_ = os.WriteFile(file, []byte(`{"name":"w","definitionVersion":"V4","tags":["old"],"analytics":{"sampling":{"value":12345678901234567}}}`), 0o600)

	tc, r := newTC(t, map[string][]reply{
		shardTagsQ: ok(shardTags), createP: ok(`{"id":"api-9","name":"w","tags":["aws"]}`),
	}, "json")

	if err := testutil.Execute(newCreateCmd(tc.Factory), "-f", file, "--tag", "aws"); err != nil {
		t.Fatal(err)
	}

	if tags := createdTags(t, r); len(tags) != 1 || tags[0] != "aws" || !strings.Contains(string(r.bodies[createP]), "12345678901234567") {
		t.Fatalf("body %s", r.bodies[createP])
	}

	arr := filepath.Join(dir, "arr.json")
	_ = os.WriteFile(arr, []byte(`[1]`), 0o600)

	tc, r = newTC(t, map[string][]reply{shardTagsQ: ok(shardTags)}, "json")
	if err := testutil.Execute(newCreateCmd(tc.Factory), "-f", arr, "--tag", "aws"); exitCode(err) != 2 || len(r.mutating()) != 0 {
		t.Fatalf("array: exit %d", exitCode(err))
	}
}

func TestCreateTagDryRunAndExample(t *testing.T) {
	tc, r := newTC(t, map[string][]reply{shardTagsQ: ok(shardTags), verifyP: ok(`{"ok":true}`)}, "table")

	if err := testutil.Execute(newCreateCmd(tc.Factory), flagCreateArgs("--dry-run", "--tag", "aws")...); err != nil ||
		!strings.Contains(tc.Out.String(), "Sharding tags: aws") || len(writes(r)) != 0 {
		t.Fatalf("err %v, out %q", err, tc.Out.String())
	}

	tc, _ = newTC(t, nil, "json")
	if err := testutil.Execute(newCreateCmd(tc.Factory), "--example", "--tag", "aws"); exitCode(err) != 2 {
		t.Fatalf("--example --tag: exit %d", exitCode(err))
	}
}
