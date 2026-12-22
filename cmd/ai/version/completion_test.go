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

package version

import (
	"encoding/json"
	"reflect"
	"testing"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/testutil"
)

func modulesClient(body []byte, status int) *client.RecordingClient {
	return client.NewRecordingClient(&client.FakeClient{GetFunc: func(string) ([]byte, error) {
		if status >= 400 {
			return nil, client.MapHTTPError(status, []byte(`{"message":"synthetic"}`))
		}

		return body, nil
	}})
}

// Errors class: a modules error keeps its exit code (403 -> 4, 404 -> 5,
// 500 -> 9), stdout stays empty, and exactly one GET was made.
func TestVersionKeepsServerErrorCodes(t *testing.T) {
	for status, want := range map[int]int{403: 4, 404: 5, 500: 9} {
		rec := modulesClient(nil, status)
		tc := testutil.NewFactory(rec)

		err := execute(versionCmd(t, tc))
		if code := clierr.Classify(err).ExitCode(); code != want || tc.Out.Len() != 0 || len(rec.Calls()) != 1 {
			t.Errorf("%d: exit %d out %q calls %d, want %d, no output, one call", status, code, tc.Out.String(), len(rec.Calls()), want)
		}
	}

	rec := modulesClient([]byte("<html>"), 200)
	tc := testutil.NewFactory(rec)

	if err := execute(versionCmd(t, tc)); err == nil || tc.Out.Len() != 0 {
		t.Fatalf("a non-JSON modules body: err %v out %q, want an error and no output", err, tc.Out.String())
	}
}

// json and yaml decode to the same document over the real service; a
// module of the matrix at another version, or missing, gives verified false.
func TestVersionFormatsAndMatrixDrift(t *testing.T) {
	render := func(format string, body []byte) Output {
		tc := testutil.NewFactory(modulesClient(body, 200))
		tc.Factory.OutputFormat = format

		if err := execute(versionCmd(t, tc)); err != nil {
			t.Fatal(err)
		}

		var out Output

		var err error
		if format == "yaml" {
			var v any
			if err = yaml.Unmarshal(tc.Out.Bytes(), &v); err == nil {
				b, _ := json.Marshal(v)
				err = json.Unmarshal(b, &out)
			}
		} else {
			err = json.Unmarshal(tc.Out.Bytes(), &out)
		}

		if err != nil {
			t.Fatalf("-o %s does not decode: %v", format, err)
		}

		return out
	}

	body := recordedModules(t)
	if j, y := render("json", body), render("yaml", body); !reflect.DeepEqual(j, y) || !j.Verified {
		t.Fatalf("json %+v and yaml %+v differ or are not verified", j, y)
	}

	for name, mods := range map[string]string{
		"aim drift":    `[{"id":"apim","version":"4.14.3"},{"id":"aim","version":"6.0.1"},{"id":"authz","version":"3.25.3"},{"id":"edge","version":"3.0.1"}]`,
		"edge missing": `[{"id":"apim","version":"4.14.3"},{"id":"aim","version":"6.0.0"},{"id":"authz","version":"3.25.3"}]`,
		"apim missing": `[{"id":"aim","version":"6.0.0"},{"id":"authz","version":"3.25.3"},{"id":"edge","version":"3.0.1"}]`,
	} {
		if out := render("json", []byte(mods)); out.Verified {
			t.Errorf("%s: verified true", name)
		} else if name == "apim missing" && out.Server.APIM != "" {
			t.Errorf("%s: server.apim = %q, want empty", name, out.Server.APIM)
		}
	}
}

// -q on the table prints nothing, after the modules and gateway reads.
func TestVersionQuietTable(t *testing.T) {
	rec := modulesClient(recordedModules(t), 200)
	tc := testutil.NewFactory(rec)
	tc.Factory.Quiet = true

	if err := execute(versionCmd(t, tc)); err != nil || tc.Out.Len() != 0 || len(rec.Calls()) != 2 {
		t.Fatalf("err %v out %q calls %d", err, tc.Out.String(), len(rec.Calls()))
	}
}
