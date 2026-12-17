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

package aicmd

import (
	"net/url"
	"os"
	"path"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/factory"
)

// Environment variables involved in target selection.
const (
	EnvAPIMURL   = "GCTL_APIM_URL"
	EnvAPIMToken = "GCTL_APIM_TOKEN" //nolint:gosec // the name of an environment variable, not a credential
	EnvOrg       = "GCTL_ORG"
	EnvEnv       = "GCTL_ENV"
	EnvProtected = "GCTL_PROTECTED"
)

// Target identifies where a command acts. It is printed in every write or
// dangerous plan and result and is bound into confirm tokens (SEC-07).
type Target struct {
	Context string `json:"context"`
	Host    string `json:"host"`
	// BasePath is the normalised path of the context URL ("" at the root).
	// Two APIM instances served from one host under different paths are two
	// targets, so a confirm token minted for one never validates on the
	// other (review SEC3-R3-04).
	BasePath  string `json:"basePath,omitempty"`
	Org       string `json:"org"`
	Env       string `json:"env"`
	Protected bool   `json:"protected"`
}

// TargetOf builds the target of the resolved context. The host is
// scheme://host[:port] and the base path is the cleaned URL path; userinfo,
// query and fragment are never included.
func TargetOf(f *factory.Factory) Target {
	return TargetOfResolved(f.Resolved)
}

// TargetOfResolved is the target of a resolved context: the command's own
// (TargetOf) or another one a command writes to (a promotion target).
func TargetOfResolved(r *config.ResolvedContext) Target {
	if r == nil {
		return Target{}
	}

	return Target{
		Context:   r.Name,
		Host:      hostOnly(r.URL),
		BasePath:  basePath(r.URL),
		Org:       r.Org,
		Env:       r.Env,
		Protected: r.Protected,
	}
}

func hostOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}

	return u.Scheme + "://" + u.Host
}

// basePath returns the cleaned, escaped path of raw without a trailing
// slash: "https://h/prod/" and "https://h/prod" give "/prod", the root gives "".
func basePath(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}

	p := path.Clean("/" + u.EscapedPath())
	if p == "/" {
		return ""
	}

	return p
}

// CheckTargetConflict enforces SEC-07 inside ai: env-var credentials ignore
// --context, and GCTL_ORG/GCTL_ENV silently beat --org/--env in the house
// resolver, so an explicit conflicting flag is a usage error instead.
func CheckTargetConflict(cmd *cobra.Command) error {
	envMode := os.Getenv(EnvAPIMURL) != "" && os.Getenv(EnvAPIMToken) != ""

	if fl := cmd.Flag("context"); envMode && fl != nil && fl.Changed {
		return clierr.Usage("conflicting target: GCTL_APIM_URL/GCTL_APIM_TOKEN are set, so --context would be ignored").
			WithHint("unset GCTL_APIM_URL and GCTL_APIM_TOKEN, or drop --context")
	}

	for flag, env := range map[string]string{"org": EnvOrg, "env": EnvEnv} {
		fl := cmd.Flag(flag)
		if fl == nil || !fl.Changed {
			continue
		}

		if v := os.Getenv(env); v != "" && v != fl.Value.String() {
			return clierr.Usage("conflicting target: --%s differs from %s", flag, env).
				WithHint("unset " + env + " or pass the same value")
		}
	}

	return nil
}
