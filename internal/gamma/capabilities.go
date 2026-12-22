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
	"strconv"
	"strings"

	"gravitee.io/gctl/internal/clierr"
)

// DiscoveryService reads server versions, licences and the calling user.
type DiscoveryService interface {
	// Modules is GET {GAMMA}/modules: [{id,name,scope,version,…}].
	Modules() ([]byte, error)
	// Settings is GET {AIM}/_settings: {features, licensedFeatures}.
	Settings() ([]byte, error)
	// CurrentUser is GET /management/organizations/{org}/user (AI-CONN-001).
	CurrentUser() ([]byte, error)
	// Capabilities parses Modules once per process.
	Capabilities() (*Capabilities, error)
	// CheckRequires enforces gctl.io/requires gates (exit 8 when unmet).
	CheckRequires(reqs []string) error
}

// VerifiedMatrix is the server combination is verified on.
var VerifiedMatrix = map[string]string{
	"apim":  "4.14.3",
	"aim":   "6.0.0",
	"authz": "3.25.3",
	"edge":  "3.0.1",
}

// Capabilities summarises the server. APIM is the version of the Gamma
// "apim" module, which can differ from the APIM node's own version (an image
// may bundle newer Gamma modules).
type Capabilities struct {
	Modules  map[string]string `json:"modules"`
	APIM     string            `json:"apim"`
	Verified bool              `json:"verified"`
	// Compatible is true when every module of the verified matrix is
	// present at the verified major.minor (a patch release differs).
	Compatible bool `json:"compatible"`
}

// Modules implements DiscoveryService.
func (s *service) Modules() ([]byte, error) {
	return s.get(s.gamma().Lit("modules").Build())
}

// Settings implements DiscoveryService.
func (s *service) Settings() ([]byte, error) {
	return s.get(s.aim().Lit("_settings").Build())
}

// CurrentUser implements DiscoveryService.
func (s *service) CurrentUser() ([]byte, error) {
	return s.get(s.v1org().Lit("user").Build())
}

// Capabilities implements DiscoveryService. Modules are keyed by id, never by
// their display name.
func (s *service) Capabilities() (*Capabilities, error) {
	s.capsOnce.Do(func() {
		data, err := s.Modules()
		if err != nil {
			s.capsErr = err

			return
		}

		var mods []struct {
			ID      string `json:"id"`
			Version string `json:"version"`
		}

		if err := decode(data, &mods); err != nil {
			s.capsErr = err

			return
		}

		caps := &Capabilities{Modules: map[string]string{}}
		for _, m := range mods {
			if m.ID != "" {
				caps.Modules[m.ID] = m.Version
			}
		}

		caps.APIM = caps.Modules["apim"]
		caps.Verified = IsVerified(caps.Modules)
		caps.Compatible = IsCompatible(caps.Modules)
		s.caps = caps
	})

	return s.caps, s.capsErr
}

// gammaModules are the modules the management API does not load when Gamma
// is disabled ("Gamma is disabled. Plugin authz|apim|aim|edge not loaded").
var gammaModules = []string{"aim", "authz", "edge"}

// GammaDisabledHint is the remediation for a Gamma that is installed but
// disabled; the deploy check (DEP-P021) says the same.
const GammaDisabledHint = "Gamma is installed but disabled (the aim, authz and edge modules are not loaded): set " +
	"gravitee_gamma_enabled=true (Helm: gamma.enabled: true) on the management API and on every gateway, then restart them"

// GammaDisabled reports a module list without any Gamma module: the
// server answers, but Gamma is installed and disabled.
func GammaDisabled(modules map[string]string) bool {
	for _, m := range gammaModules {
		if _, ok := modules[m]; ok {
			return false
		}
	}

	return true
}

// IsVerified reports whether every module of the verified matrix is present
// at exactly the verified version.
func IsVerified(modules map[string]string) bool {
	for id, v := range VerifiedMatrix {
		if modules[id] != v {
			return false
		}
	}

	return true
}

// IsCompatible reports whether every module of the verified matrix is
// present at the verified major.minor: patch releases (4.14.5 for 4.14.3,
// 6.0.1 for 6.0.0) keep the API the commands were verified against.
func IsCompatible(modules map[string]string) bool {
	for id, v := range VerifiedMatrix {
		if !SameMinor(modules[id], v) {
			return false
		}
	}

	return true
}

// SameMinor reports whether two versions share major and minor ("4.14.5"
// and "4.14.3"); a missing or unparsable version never matches.
func SameMinor(a, b string) bool {
	ma, oka := majorMinor(a)
	mb, okb := majorMinor(b)

	return oka && okb && ma == mb
}

func majorMinor(v string) (string, bool) {
	parts := strings.SplitN(strings.TrimPrefix(strings.TrimSpace(v), "v"), ".", 3)
	if len(parts) < 2 {
		return "", false
	}

	for _, p := range parts[:2] {
		if _, err := strconv.Atoi(p); err != nil {
			return "", false
		}
	}

	return parts[0] + "." + parts[1], true
}

// CheckRequires implements DiscoveryService. Requirements look like
// "aim>=6.0.0", "apim>=4.14" or "licence:gamma-aim-hitl".
func (s *service) CheckRequires(reqs []string) error {
	if len(reqs) == 0 {
		return nil
	}

	caps, err := s.Capabilities()
	if err != nil {
		return err
	}

	for _, r := range reqs {
		if lic, ok := strings.CutPrefix(r, "licence:"); ok {
			if err := s.checkLicence(lic); err != nil {
				return err
			}

			continue
		}

		if err := checkVersionReq(r, caps.Modules); err != nil {
			return err
		}
	}

	return nil
}

func (s *service) checkLicence(feature string) error {
	data, err := s.Settings()
	if err != nil {
		return err
	}

	var settings struct {
		LicensedFeatures []string `json:"licensedFeatures"`
	}

	if err := decode(data, &settings); err != nil {
		return err
	}

	for _, f := range settings.LicensedFeatures {
		if f == feature {
			return nil
		}
	}

	return clierr.Unsupported("this command requires the licensed feature %q", feature)
}

func checkVersionReq(req string, modules map[string]string) error {
	id, minVersion, ok := strings.Cut(req, ">=")
	if !ok {
		return clierr.New(clierr.CodeError, "malformed requirement %q", req)
	}

	have, present := modules[id]
	if !present {
		return clierr.Unsupported("this command requires the %s module, which the server does not report", id)
	}

	if CompareVersions(have, minVersion) < 0 {
		return clierr.Unsupported("this command requires %s>=%s, the server has %s", id, minVersion, clierr.Sanitize(have))
	}

	return nil
}

// CompareVersions compares dotted numeric versions ("4.14.3" vs "4.14").
// Missing parts count as 0; a non-numeric suffix on a part is ignored.
func CompareVersions(a, b string) int {
	pa, pb := strings.Split(a, "."), strings.Split(b, ".")

	for i := range max(len(pa), len(pb)) {
		na, nb := versionPart(pa, i), versionPart(pb, i)
		if na != nb {
			if na < nb {
				return -1
			}

			return 1
		}
	}

	return 0
}

func versionPart(parts []string, i int) int {
	if i >= len(parts) {
		return 0
	}

	digits := strings.TrimLeftFunc(parts[i], func(r rune) bool { return r < '0' || r > '9' })
	end := strings.IndexFunc(digits, func(r rune) bool { return r < '0' || r > '9' })

	if end >= 0 {
		digits = digits[:end]
	}

	n, _ := strconv.Atoi(digits)

	return n
}
