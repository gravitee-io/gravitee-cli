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

package gateway

import (
	"encoding/json"
	"path/filepath"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const (
	instQ = "GET /management/organizations/DEFAULT/environments/DEFAULT/instances?includeStopped=false&page=0&size=100"
	insts = `{"content":[{"id":"g1","hostname":"gw-a","version":"4.14.0 (build: 1) revision#x","tags":["internal"],"last_heartbeat_at":1796748417174},` +
		`{"id":"g2","hostname":"gw-b","version":"4.14.0","last_heartbeat_at":1796748417174}],"totalElements":2}`
	apiG = "GET /management/v2/environments/DEFAULT/apis/api-1"
)

func runGW(t *testing.T, routes map[string][]apimtest.Reply, format string, args ...string) (string, error) {
	t.Helper()

	tc, _ := apimtest.Context(routes, format)
	err := testutil.Execute(NewGatewayCmd(tc.Factory), append(args, "-o", format)...)

	return tc.Out.String(), err
}

func TestGatewayListShowsTagsAndDeploys(t *testing.T) {
	out, err := runGW(t, map[string][]apimtest.Reply{instQ: apimtest.OK(insts), apiG: apimtest.OK(`{"id":"api-1","tags":["external"]}`)},
		"table", "list", "--api", "api-1")
	if err != nil {
		t.Fatal(err)
	}

	testutil.Golden(t, filepath.Join("testdata", "list.table.golden"), []byte(out))

	out, err = runGW(t, map[string][]apimtest.Reply{instQ: apimtest.OK(insts), apiG: apimtest.OK(`{"id":"api-1","tags":["internal"]}`)},
		"json", "list", "--api", "api-1")
	if err != nil {
		t.Fatal(err)
	}

	var rows []map[string]any
	if json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 2 || rows[0]["deploysApi"] != true || rows[1]["deploysApi"] != true {
		t.Fatalf("rows %s", out)
	}

	out, err = runGW(t, map[string][]apimtest.Reply{instQ: apimtest.OK(`{"content":[],"totalElements":0}`)}, "table", "list")
	if err != nil || !strings.Contains(out, "No running gateway") {
		t.Fatalf("empty: %v %q", err, out)
	}
}
