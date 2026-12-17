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

package deploy

import (
	"regexp"
	"strconv"
	"strings"

	"gopkg.in/yaml.v3"
)

// Roles of a component (what an image or chart section runs).
const (
	roleAPIMGateway = "apim-gateway"
	roleAPIMMgmt    = "apim-management-api"
	roleAPIMConsole = "apim-management-ui"
	roleAPIMPortal  = "apim-portal-ui"
	roleGammaUI     = "gamma-ui"
	roleAMGateway   = "am-gateway"
	roleAMMgmt      = "am-management-api"
	roleAMConsole   = "am-management-ui"
	roleMongo       = "mongo"
	roleES          = "elasticsearch"
	roleOpenSearch  = "opensearch"
	roleRedis       = "redis"
	roleOther       = "other"
)

// component is one service (Compose) or chart section (Helm) of a file,
// in the shape the version and pitfall rules share.
type component struct {
	name      string
	path      string
	role      string
	image     string
	tag       string
	imageLine int
	env       []envVar
	node      *yaml.Node
}

func (c component) gravitee() bool {
	return strings.HasPrefix(c.role, "apim-") || strings.HasPrefix(c.role, "am-") || c.role == roleGammaUI
}

func (c component) product() string {
	if strings.HasPrefix(c.role, "am-") {
		return ProductAM
	}

	return ProductAPIM
}

var graviteeRoles = []string{
	roleAPIMGateway, roleAPIMMgmt, roleAPIMConsole, roleAPIMPortal, roleGammaUI,
	roleAMGateway, roleAMMgmt, roleAMConsole,
}

// roleOfImage classifies an image reference by its repository name.
func roleOfImage(image string) string {
	repo, _ := splitImage(image)
	last := repo[strings.LastIndex(repo, "/")+1:]

	for _, r := range graviteeRoles {
		if last == r {
			return r
		}
	}

	switch {
	case last == "am-webui":
		return roleAMConsole
	case strings.HasPrefix(last, "mongo"):
		return roleMongo
	case strings.HasPrefix(last, "elasticsearch"):
		return roleES
	case strings.HasPrefix(last, "opensearch"):
		return roleOpenSearch
	case strings.HasPrefix(last, "redis"):
		return roleRedis
	default:
		return roleOther
	}
}

// splitImage splits repo[:tag][@digest] into repo and tag ("" when none).
func splitImage(image string) (string, string) {
	image, _, _ = strings.Cut(image, "@")

	slash := strings.LastIndex(image, "/")
	colon := strings.LastIndex(image, ":")

	if colon > slash {
		return image[:colon], image[colon+1:]
	}

	return image, ""
}

// composeComponents lists the services of a Compose file.
func composeComponents(doc *yaml.Node) []component {
	var out []component

	for _, p := range pairs(get(doc, "services")) {
		c := component{name: p.key, path: "services." + p.key, node: p.v, role: roleOther, env: composeEnv(p.v)}

		if img := get(p.v, "image"); img != nil {
			c.image, c.imageLine = img.Value, img.Line
			_, c.tag = splitImage(img.Value)
			c.role = roleOfImage(img.Value)
		}

		out = append(out, c)
	}

	return out
}

// helmSections maps the chart sections of each product to their role.
var helmSections = map[string][][2]string{
	ProductAPIM: {{"api", roleAPIMMgmt}, {"gateway", roleAPIMGateway}, {"ui", roleAPIMConsole}, {"portal", roleAPIMPortal}, {"gammaUi", roleGammaUI}},
	ProductAM:   {{"api", roleAMMgmt}, {"gateway", roleAMGateway}, {"ui", roleAMConsole}},
}

// helmComponents lists the Gravitee sections of a values file.
func helmComponents(doc *yaml.Node, product string) []component {
	var out []component

	for _, s := range helmSections[product] {
		sec := get(doc, s[0])
		if sec == nil {
			continue
		}

		c := component{name: s[0], path: s[0], role: s[1], node: sec, env: helmEnv(sec)}

		if tag := getPath(sec, "image", "tag"); tag != nil {
			c.tag, c.imageLine = tag.Value, tag.Line
			c.image = scalar(getPath(sec, "image", "repository")) + ":" + tag.Value
		}

		out = append(out, c)
	}

	return out
}

var versionRE = regexp.MustCompile(`^v?(\d+)(?:\.(\d+))?(?:\.(\d+))?`)

// version is a parsed release number; -1 marks a missing part.
type version struct{ major, minor, patch int }

func parseVersion(s string) (version, bool) {
	m := versionRE.FindStringSubmatch(s)
	if m == nil {
		return version{}, false
	}

	v := version{major: atoi(m[1]), minor: -1, patch: -1}
	if m[2] != "" {
		v.minor = atoi(m[2])
	}

	if m[3] != "" {
		v.patch = atoi(m[3])
	}

	return v, true
}

func atoi(s string) int {
	n, _ := strconv.Atoi(s)

	return n
}

// line returns "major.minor" ("major" when the minor is missing).
func (v version) line() string {
	if v.minor < 0 {
		return strconv.Itoa(v.major)
	}

	return strconv.Itoa(v.major) + "." + strconv.Itoa(v.minor)
}

// atLeast reports whether v >= o, treating missing parts as 0.
func (v version) atLeast(o version) bool {
	a := [3]int{v.major, max(v.minor, 0), max(v.patch, 0)}
	b := [3]int{o.major, max(o.minor, 0), max(o.patch, 0)}

	for i := range a {
		if a[i] != b[i] {
			return a[i] > b[i]
		}
	}

	return true
}
