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

package cmd

import (
	"strings"
	"testing"

	"gravitee.io/gctl/internal/cmdmeta"
)

// FB-16: commands --json states each list's -o json shape.
func TestListOutputShapes(t *testing.T) {
	root := NewRootCmdRO("t")

	for path, want := range map[string]string{
		"ai mcp-proxy list":     cmdmeta.ShapeEnvelope,
		"ai plugin list":        cmdmeta.ShapeEnvelope,
		"apim environment list": cmdmeta.ShapeArray,
		"apim api list":         cmdmeta.ShapeServer,
		"am user list":          cmdmeta.ShapeServer,
		"ai mcp-proxy get":      "",
	} {
		c, _, err := root.Find(strings.Fields(path))
		if err != nil {
			t.Fatalf("%s: %v", path, err)
		}

		if got := cmdmeta.Describe(c, true).OutputShape; got != want {
			t.Errorf("%s: outputShape %q, want %q", path, got, want)
		}
	}
}
