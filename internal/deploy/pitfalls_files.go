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
	"os"
	"path/filepath"
	"regexp"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/redact"
)

// esDataDir is where the official Elasticsearch image keeps its data.
const esDataDir = "/usr/share/elasticsearch/data"

// maxLicenceBytes bounds the licence read (a licence is under 2 KiB).
const maxLicenceBytes = 64 << 10

var base64TextRE = regexp.MustCompile(`^[A-Za-z0-9+/=\r\n]+$`)

// checkComposeService runs the per-service Compose pitfalls.
func (c *checkCtx) checkComposeService(comp component) {
	c.checkTag(comp)
	c.checkLicenceMounts(comp)
	c.checkHealthcheckURL(comp)

	if c.opts.Fragment || (comp.role != roleMongo && comp.role != roleES && comp.role != roleOpenSearch) {
		return
	}

	if get(comp.node, "healthcheck") == nil {
		c.add(finding(RuleStoreHealthcheck, comp.path, comp.imageLine, "%s (%s) has no healthcheck", comp.name, comp.role))
	}

	vols := items(get(comp.node, "volumes"))
	if len(vols) == 0 {
		c.add(finding(RuleStoreVolume, comp.path, comp.imageLine, "%s (%s) has no volume: its data is lost with the container", comp.name, comp.role))

		return
	}

	if comp.role == roleES {
		c.checkESDataPath(comp, vols)
	}
}

func (c *checkCtx) checkTag(comp component) {
	if comp.image == "" || strings.Contains(comp.image, "${") {
		return
	}

	switch v, ok := parseVersion(comp.tag); {
	case comp.tag == "" || comp.tag == "latest":
		c.add(finding(RuleUnpinnedTag, comp.path+".image", comp.imageLine, "%s: image %s is not pinned", comp.name, comp.image))
	case ok && (v.minor < 0 || v.patch < 0):
		c.add(finding(RuleFloatingTag, comp.path+".image", comp.imageLine, "%s: tag %s follows a release line", comp.name, comp.tag))
	}
}

func (c *checkCtx) checkHelmTag(comp component) {
	if comp.tag == "" || strings.Contains(comp.tag, "{{") {
		return
	}

	c.checkTag(component{name: comp.name, path: comp.path, image: comp.image, tag: comp.tag, imageLine: comp.imageLine})
}

func (c *checkCtx) checkESDataPath(comp component, vols []*yaml.Node) {
	for _, v := range vols {
		if _, dst, _ := mountSource(v); strings.HasPrefix(dst, esDataDir) {
			return
		}
	}

	c.add(finding(RuleESDataPath, comp.path+".volumes", vols[0].Line,
		"%s: no volume is mounted on %s, so the index data is not persisted", comp.name, esDataDir))
}

func (c *checkCtx) checkHealthcheckURL(comp component) {
	hc := get(get(comp.node, "healthcheck"), "test")

	var parts []string
	if s := scalar(hc); s != "" {
		parts = append(parts, s)
	}

	for _, it := range items(hc) {
		parts = append(parts, it.Value)
	}

	for _, p := range parts {
		if strings.Contains(p, "<http") {
			c.add(finding(RuleHealthcheckURL, comp.path+".healthcheck", hc.Line,
				"%s: the healthcheck URL is wrapped in < >, so the probe never succeeds", comp.name))

			return
		}
	}
}

// checkLicenceMounts runs DEP-P001 and DEP-P002 on the licence bind mounts.
func (c *checkCtx) checkLicenceMounts(comp component) {
	for _, v := range items(get(comp.node, "volumes")) {
		src, dst, named := mountSource(v)
		if named || !strings.Contains(strings.ToLower(dst), "license") {
			continue
		}

		if !mountReadOnly(v) {
			c.add(licenceDocs(comp, finding(RuleLicenceWritable, comp.path+".volumes", v.Line, "%s: the licence is mounted read-write", comp.name)))
		}

		if c.licenceIsBase64(src) {
			c.add(licenceDocs(comp, finding(RuleLicenceBase64, comp.path+".volumes", v.Line,
				"%s: the mounted licence file is base64 text; the licence loader reads the decoded binary and reports a corrupted licence", comp.name)))
		}
	}
}

// licenceDocs points a licence finding on an AM component at the AM
// licence page instead of the APIM one (R2-F7).
func licenceDocs(comp component, f Finding) Finding {
	if f.Docs == docsLicence && (comp.role == roleAMGateway || comp.role == roleAMMgmt) {
		f.Docs = docsAMLicence
	}

	return f
}

func mountReadOnly(v *yaml.Node) bool {
	if v.Kind == yaml.MappingNode {
		return scalar(get(v, "read_only")) == "true"
	}

	parts := strings.Split(v.Value, ":")
	if len(parts) < 3 {
		return false
	}

	for _, opt := range strings.Split(parts[len(parts)-1], ",") {
		if opt == "ro" {
			return true
		}
	}

	return false
}

// licenceIsBase64 reads a local licence file (never printed) and reports
// whether it is base64 text. Only paths relative to the checked file or
// absolute paths are read, and only when BaseDir is set.
func (c *checkCtx) licenceIsBase64(src string) bool {
	if c.opts.BaseDir == "" || src == "" || strings.ContainsAny(src, "$~") {
		return false
	}

	p := src
	if !filepath.IsAbs(p) {
		p = filepath.Join(c.opts.BaseDir, p)
	}

	st, err := os.Stat(p)
	if err != nil || !st.Mode().IsRegular() || st.Size() == 0 || st.Size() > maxLicenceBytes {
		return false
	}

	data, err := os.ReadFile(p) //nolint:gosec // the user's own licence path, read to classify only
	if err != nil {
		return false
	}

	return len(strings.TrimSpace(string(data))) >= 16 && base64TextRE.Match(data)
}

// checkGlobalNames reports fixed container names and global network or
// volume names once each (DEP-P017).
func (c *checkCtx) checkGlobalNames() {
	var named []string

	line := 0

	for _, comp := range c.components {
		if n := get(comp.node, "container_name"); n != nil {
			named = append(named, n.Value)

			if line == 0 {
				line = n.Line
			}
		}
	}

	if len(named) > 0 {
		c.add(finding(RuleGlobalNames, "services", line, "fixed container_name on %d service(s): %s", len(named), strings.Join(named, ", ")))
	}

	for _, top := range []string{"networks", "volumes"} {
		for _, p := range pairs(get(c.doc, top)) {
			if n := get(p.v, "name"); n != nil && !strings.Contains(n.Value, "${") {
				c.add(finding(RuleGlobalNames, top+"."+p.key, n.Line, "%s %q uses the global name %q", strings.TrimSuffix(top, "s"), p.key, n.Value))
			}
		}
	}
}

// checkComposeAdmin reports an APIM management API that keeps the default
// in-memory admin password (no override variable, no mounted gravitee.yml).
func (c *checkCtx) checkComposeAdmin() {
	for _, comp := range c.components {
		if comp.role != roleAPIMMgmt || c.opts.Fragment {
			continue
		}

		if mountsConfig(comp.node) {
			continue
		}

		defaults := defaultsFor(c.opts.Version)

		switch e, ok := lookupEnv(comp.env, "gravitee_security_providers_0_users_0_password"); {
		case !ok:
			c.add(finding(RuleDefaultAdmin, comp.path, comp.imageLine,
				"%s: no admin password override, so the console admin keeps the documented default credentials", comp.name))
		case e.value != "" && isDefault(composeLiteral(e.value), defaults["adminPasswordBcrypt"]):
			c.add(finding(RuleDefaultAdmin, comp.path, e.line,
				"%s: the admin password override is the documented default hash", comp.name))
		}

		switch e, ok := lookupEnv(comp.env, "gravitee_jwt_secret"); {
		case !ok || strings.TrimSpace(e.value) == "":
			c.add(finding(RuleDefaultJWTSecret, comp.path, comp.imageLine,
				"%s: gravitee_jwt_secret is not set, so console tokens are signed with the documented default secret", comp.name))
		case isDefault(composeLiteral(e.value), defaults["jwtSecret"]):
			c.add(finding(RuleDefaultJWTSecret, comp.path, e.line, "%s: gravitee_jwt_secret is the documented default", comp.name))
		}
	}
}

// composeLiteral is the value Compose hands the container for an
// environment value: surrounding space trimmed and every $$ (the escape
// Compose requires for a literal dollar, as in a bcrypt hash) read as $
// (WP9-R2-02).
func composeLiteral(v string) string {
	return strings.ReplaceAll(strings.TrimSpace(v), "$$", "$")
}

// defaultsFor returns the fingerprinted documented defaults for a version;
// tests swap it for synthetic ones.
var defaultsFor = apimDefaults

// apimDefaults are the fingerprints of the documented defaults of the APIM
// chart for a version (the default admin hash and JWT secret the Compose
// files share), or none
// when the catalogue has no chart for it.
func apimDefaults(version string) map[string]string {
	idx, err := Catalog()
	if err != nil {
		return map[string]string{}
	}

	if version == "" || !idx.HasVersion(version) {
		version = idx.DefaultVersion()
	}

	ch, ok := idx.ChartFor(ProductAPIM, version)
	if !ok {
		return map[string]string{}
	}

	keys, err := ChartKeysFor(ch)
	if err != nil || keys.Defaults == nil {
		return map[string]string{}
	}

	return keys.Defaults
}

func mountsConfig(svc *yaml.Node) bool {
	for _, v := range items(get(svc, "volumes")) {
		if _, dst, _ := mountSource(v); strings.HasSuffix(dst, "/config/gravitee.yml") {
			return true
		}
	}

	return false
}

// checkHelmSecrets reports literal secrets and localhost datastore targets
// anywhere in a values file.
func (c *checkCtx) checkHelmSecrets() {
	walkScalars(c.doc, "", func(path string, s *yaml.Node) {
		last := path[strings.LastIndex(path, ".")+1:]
		if tlsVerifyOff(last, s.Value) {
			c.add(finding(RuleTLSVerifyOff, path, s.Line, "%s turns TLS verification off", path))
		}

		if s.Value == "" || s.Tag == "!!null" || isReference(s.Value) || notSecretValue(s.Value) {
			return
		}

		c.checkHelmInlineSecret(path, last, s)

		if strings.HasPrefix(path, "api.") && strings.HasSuffix(strings.ToLower(last), "cors-allow-origin") && anyOrigin(s.Value) {
			c.add(finding(RuleCORSAnyOrigin, path, s.Line, "%s allows every origin on the management API", path))
		}

		if isDatastoreTarget(path) && localhostRE.MatchString(s.Value) && !strings.HasPrefix(path, "ui.") && !strings.HasPrefix(path, "portal.") {
			c.add(finding(RuleLocalhostTarget, path, s.Line, "%s points at localhost, which is the pod itself", path))
		}
	})
}

// checkHelmInlineSecret reports a secret key with a literal value, or a
// literal password in a URI (DEP-P008).
func (c *checkCtx) checkHelmInlineSecret(path, last string, s *yaml.Node) {
	licence := path == "license.key" || strings.HasSuffix(path, ".license.key")

	switch {
	case (licence || redact.IsSecretKey(last)) && last != "adminPasswordBcrypt" && last != "jwtSecret" && !placeholderRE.MatchString(s.Value):
		c.add(finding(RuleInlineSecret, path, s.Line, "%s holds its value inline", path))
	case !underEnv(path) && uriPassword(s.Value):
		// WP9-R2-03: the rule the Compose check applies to an environment
		// value (env entries are checked there).
		c.add(finding(RuleInlineSecret, path, s.Line, "%s carries a password in its URI", path))
	}
}

// underEnv reports a values path inside an env list, which the per-component
// environment checks already cover.
func underEnv(path string) bool {
	return strings.Contains("."+path+".", ".env.")
}

// bindHostRE matches a server's own bind address (services.core.http.host,
// http.host): localhost there is deliberate.
var bindHostRE = regexp.MustCompile(`(^|\.)(services\.[^.]+\.)?http\.host$`)

func isDatastoreTarget(path string) bool {
	if bindHostRE.MatchString(path) {
		return false
	}

	last := path[strings.LastIndex(path, ".")+1:]

	return last == "uri" || last == "endpoints" || last == "host" || last == "hosts" || last == "servers" || last == "url" && strings.Contains(path, "jdbc")
}

// checkHelmAdmin runs DEP-P009 and DEP-P010 on an APIM values file that
// installs the platform (api and gateway sections).
func (c *checkCtx) checkHelmAdmin() {
	if c.opts.Fragment || c.opts.Product != ProductAPIM || get(c.doc, "api") == nil || get(c.doc, "gateway") == nil {
		return
	}

	defaults := map[string]string{}
	if c.keys != nil {
		defaults = c.keys.Defaults
	}

	if scalar(get(c.doc, "adminAccountEnable")) != "false" {
		if h := scalar(get(c.doc, "adminPasswordBcrypt")); h == "" || isDefault(h, defaults["adminPasswordBcrypt"]) {
			c.add(finding(RuleDefaultAdmin, "adminPasswordBcrypt", lineOf(get(c.doc, "adminPasswordBcrypt")),
				"adminPasswordBcrypt is the chart default, so the console admin keeps the default password"))
		}
	}

	if s := scalar(get(c.doc, "jwtSecret")); s == "" || isDefault(s, defaults["jwtSecret"]) {
		c.add(finding(RuleDefaultJWTSecret, "jwtSecret", lineOf(get(c.doc, "jwtSecret")), "jwtSecret is the chart default"))
	}
}

func lineOf(n *yaml.Node) int {
	if n == nil {
		return 0
	}

	return n.Line
}
