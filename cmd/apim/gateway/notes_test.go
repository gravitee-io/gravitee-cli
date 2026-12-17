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
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"

	"gravitee.io/gctl/internal/apim/apimtest"
	"gravitee.io/gctl/internal/testutil"
)

const tagsQ = "GET /management/organizations/DEFAULT/configuration/tags"

// A tag a gateway reports but the organization does not define
// is noted; so is a stale heartbeat.
func TestGatewayListNotesUnknownTagsAndStaleHeartbeats(t *testing.T) {
	now := time.Date(2026, 12, 16, 12, 0, 0, 0, time.UTC)
	old := gatewayNow
	gatewayNow = func() time.Time { return now }

	t.Cleanup(func() { gatewayNow = old })

	insts := fmt.Sprintf(`{"content":[`+
		`{"id":"g1","hostname":"gw-a","tags":["aws","!legacy"],"last_heartbeat_at":%d},`+
		`{"id":"g2","hostname":"gw-b","tags":["onprem"],"last_heartbeat_at":%d},`+
		`{"id":"g3","tags":[]}],"totalElements":3}`,
		now.Add(-2*time.Second).UnixMilli(), now.Add(-time.Hour).UnixMilli())
	routes := map[string][]apimtest.Reply{
		instQ: apimtest.OK(insts),
		tagsQ: apimtest.OK(`[{"id":"t1","key":"onprem"},{"id":"legacy","key":""}]`),
	}

	tc, _ := apimtest.Context(routes, "table")
	if err := testutil.Execute(NewGatewayCmd(tc.Factory), "list"); err != nil {
		t.Fatal(err)
	}

	buf, _ := tc.Factory.IOStreams.Err.(*bytes.Buffer)
	errOut := buf.String()
	for _, want := range []string{
		"Note: gateway gw-a reports sharding tag(s) [aws] that the organization does not define",
		"Note: gateway gw-b sent no heartbeat for over 30s",
		"Note: gateway g3 sent no heartbeat",
	} {
		if !strings.Contains(errOut, want) {
			t.Errorf("stderr lacks %q:\n%s", want, errOut)
		}
	}

	if strings.Contains(errOut, "gw-a sent no heartbeat") || strings.Contains(errOut, "[onprem]") {
		t.Errorf("false note:\n%s", errOut)
	}

	routes[instQ] = apimtest.OK(insts)
	routes[tagsQ] = apimtest.OK(`[{"id":"t1","key":"onprem"}]`)

	out, err := runGW(t, routes, "json", "list")
	if err != nil {
		t.Fatal(err)
	}

	var rows []map[string]any
	if json.Unmarshal([]byte(out), &rows) != nil || len(rows) != 3 || rows[0]["heartbeatStale"] != nil ||
		fmt.Sprint(rows[0]["unknownTags"]) != "[aws legacy]" || rows[1]["heartbeatStale"] != true {
		t.Fatalf("rows %s", out)
	}

	// The tag list unreadable: no unknown-tag note, the list still prints.
	out, err = runGW(t, map[string][]apimtest.Reply{instQ: apimtest.OK(insts)}, "json", "list")
	if err != nil || strings.Contains(out, "unknownTags") {
		t.Fatalf("err %v, out %s", err, out)
	}
}
