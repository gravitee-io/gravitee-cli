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

package gamma

import (
	"bufio"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
)

// Route pinning (01 §6.3 a). Each area owns testdata/routes-used/<area>.txt
// and registers a probe that calls every service method of the area with the
// placeholder id; the recorded "METHOD template" set must equal the file.
// Area work packages register their probe from routes_<area>_test.go:
//
//	func init() { registerRouteProbe("mcp", func(s Service) { _, _ = s.GetMCPProxy(probeID) }) }

const probeID = "PROBE-ID"

// probeUUID stands in for a server id the service validates as a UUID
// (wp2 authz, SR-WP2-11); template maps it to {id} like probeID.
const probeUUID = "00000000-0000-4000-8000-00000000abcd"

var routeProbes = map[string]func(s Service){}

func registerRouteProbe(area string, probe func(s Service)) {
	routeProbes[area] = probe
}

func init() {
	registerRouteProbe("discovery", func(s Service) {
		_, _ = s.Modules()
		_, _ = s.Settings()
		_, _ = s.CurrentUser()
	})
	registerRouteProbe("deployable", func(s Service) {
		_, _ = s.ListAIAPIs()
		_, _ = s.DeployableGeneral(probeID)
		_, _ = s.DeployAPI(probeID, "label")
		_, _ = s.APIDefinition(probeID)
		_, _ = s.APIDefinitionUnredacted(probeID)
		_, _ = s.APIPlans(probeID)
	})
	registerRouteProbe("analytics", func(s Service) {
		_, _ = s.RequestsCount(probeID, 1, 2)
		_, _ = s.StatusRanges(probeID, 1, 2)
	})
}

var queryValueRE = regexp.MustCompile(`=[^&]*`)

func template(c client.Call) string {
	p := strings.Replace(c.Path, "/organizations/DEFAULT", "/organizations/{org}", 1)
	p = strings.Replace(p, "/environments/DEFAULT", "/environments/{env}", 1)
	p = strings.ReplaceAll(p, probeID, "{id}")
	p = strings.ReplaceAll(p, probeUUID, "{id}")

	if c.Query != "" {
		keys := strings.Split(queryValueRE.ReplaceAllString(c.Query, ""), "&")
		sort.Strings(keys)
		p += "?" + strings.Join(keys, "&")
	}

	return c.Method + " " + p
}

func readRoutes(t *testing.T, path string) []string {
	t.Helper()

	f, err := os.Open(path) //nolint:gosec // test fixture
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()

	var lines []string

	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if l := strings.TrimSpace(sc.Text()); l != "" && !strings.HasPrefix(l, "#") {
			lines = append(lines, l)
		}
	}

	return lines
}

func TestRoutesUsedMatchTheService(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "routes-used", "*.txt"))

	areas := map[string]bool{}

	for _, file := range files {
		area := strings.TrimSuffix(filepath.Base(file), ".txt")
		areas[area] = true

		t.Run(area, func(t *testing.T) {
			probe, ok := routeProbes[area]
			if !ok {
				// A new area's file starts empty (07 §3.2): no route, no probe.
				if len(readRoutes(t, file)) == 0 {
					return
				}

				t.Fatalf("routes-used/%s.txt has no registered probe", area)
			}

			rec := client.NewRecordingClient(&client.FakeClient{
				GetFunc:  func(string) ([]byte, error) { return []byte(`{"data":[],"pagination":{"totalCount":0}}`), nil },
				PostFunc: func(string, any) ([]byte, error) { return []byte(`{}`), nil },
			})
			probe(NewService(rec, &config.ResolvedContext{Org: "DEFAULT", Env: "DEFAULT"}))

			got := map[string]bool{}
			for _, c := range rec.Calls() {
				got[template(c)] = true
			}

			var gotList []string
			for r := range got {
				gotList = append(gotList, r)
			}

			sort.Strings(gotList)

			want := readRoutes(t, file)
			sort.Strings(want)

			if strings.Join(gotList, "\n") != strings.Join(want, "\n") {
				t.Fatalf("routes differ\n--- file\n%s\n--- service\n%s", strings.Join(want, "\n"), strings.Join(gotList, "\n"))
			}
		})
	}

	for area := range routeProbes {
		if !areas[area] {
			t.Errorf("probe %q has no routes-used/%s.txt", area, area)
		}
	}
}

// TestNoAIMStatsRoute pins D10/F17: traffic numbers never come from /stats.
func TestNoAIMStatsRoute(t *testing.T) {
	files, _ := filepath.Glob(filepath.Join("testdata", "routes-used", "*.txt"))
	stats := regexp.MustCompile(`/stats(\?|$|\s)`)

	for _, file := range files {
		for _, line := range readRoutes(t, file) {
			if stats.MatchString(line) {
				t.Errorf("%s uses an AIM /stats route: %s", file, line)
			}
		}
	}
}
