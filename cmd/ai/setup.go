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

package ai

import (
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

// setup is the ai PersistentPreRunE:
//
//	output format → context (exit 3 before any HTTP call when absent, 05 F14)
//	→ transport security (SEC-08) → hardened client (SEC-08/12)
//	→ read-only guard when Factory.ReadOnly (SEC-09).
//
// Groups only print help, so they need no context.
func setup(f *factory.Factory, cmd *cobra.Command) error {
	if cmd.HasSubCommands() {
		return nil
	}

	if err := aicmd.ValidateOutput(f.OutputFormat); err != nil {
		return err
	}

	// aicmd.Confirm never lets a plan's tier fall below the leaf's base
	// tier (SEC-05).
	f.LeafTier = cmdmeta.Tier(cmd)

	// Scrub known secrets from both streams before anything is written,
	// including --debug lines (SEC-03).
	f.IOStreams.Out = aicmd.NewScrubWriter(f.IOStreams.Out)
	f.IOStreams.Err = aicmd.NewScrubWriter(f.IOStreams.Err)

	if err := aicmd.CheckTargetConflict(cmd); err != nil {
		return err
	}

	// A local-only run (for example `authz lint <file>`) calls nothing, so
	// it needs no context and gets no client.
	if cmdmeta.IsLocalRun(cmd) {
		return nil
	}

	// Only a test sets InjectedClient (with its own Client and Resolved);
	// every other path resolves the context and builds the hardened client.
	injected := f.InjectedClient && f.Resolved != nil && f.Client != nil

	if !injected {
		if err := resolveContext(f); err != nil {
			return err
		}
	}

	// The bearer token is sent in the Authorization header, a secret key:
	// register it before any output so a server that echoes it back is
	// scrubbed on both streams (SEC-03).
	aicmd.RegisterSecret(f.Resolved.Token)

	if protectedByEnv() {
		f.Resolved.Protected = true
	}

	if err := checkTransport(f); err != nil {
		return err
	}

	if !injected {
		f.Client = client.NewHTTPClient(client.HTTPClientConfig{
			BaseURL:           f.Resolved.URL,
			Token:             f.Resolved.Token,
			Version:           f.Version,
			Agent:             os.Getenv(aicmd.EnvAgent),
			InvocationID:      aicmd.InvocationID(),
			Debug:             f.Debug,
			DebugOut:          f.IOStreams.Err,
			Hardened:          true,
			AllowInsecureHTTP: f.Resolved.AllowInsecureHTTP,
		})
	}

	if f.ReadOnly {
		if _, wrapped := f.Client.(*client.ReadOnlyGuard); !wrapped {
			f.Client = client.NewReadOnlyGuard(f.Client, client.ROPostAllowList)
		}
	}

	return nil
}

// protectedByEnv reads GCTL_PROTECTED fail-closed: any value other than
// empty, 0, false, no or off marks the context protected (SEC-05).
func protectedByEnv() bool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(aicmd.EnvProtected))) {
	case "", "0", "false", "no", "off":
		return false
	default:
		return true
	}
}

// checkTransport refuses plain http to a non-loopback host before any request
// unless the (non-protected) context opts in with allowInsecureHTTP, which
// then warns on every run (SEC-08).
func checkTransport(f *factory.Factory) error {
	if !f.Resolved.AllowInsecureHTTP {
		if err := client.CheckTransportSecurity(f.Resolved.URL); err != nil {
			return clierr.Classify(err)
		}

		return nil
	}

	if f.Resolved.Protected {
		return clierr.Usage("allowInsecureHTTP is refused on a protected context").
			WithHint("use https for protected contexts")
	}

	aicmd.NewPrinter(f).Warn("context %q allows plain http: the token is sent unencrypted", f.Resolved.Name)

	return nil
}

func resolveContext(f *factory.Factory) error {
	if err := cmdutil.SetupConfig(f); err != nil {
		return clierr.New(clierr.CodeError, "failed to load the gctl configuration").WithCause(err)
	}

	if err := cmdutil.ResolveProductContext(f, "apim"); err != nil {
		return clierr.Auth("failed to resolve the apim context").WithCause(err)
	}

	if f.ContextResolveErr != nil {
		// The config error is gctl-authored ("context 'x' not found" plus a
		// "Hint:" line listing the available names), so it may be shown.
		msg, hint, _ := strings.Cut(f.ContextResolveErr.Error(), "\nHint: ")
		if strings.TrimSpace(strings.TrimPrefix(hint, "available contexts:")) == "" {
			// No hint, or an empty list of available contexts.
			hint = "run 'gctl login apim', or set GCTL_APIM_URL and GCTL_APIM_TOKEN"
		}

		return clierr.Auth("%s", clierr.Sanitize(msg)).WithHint(clierr.Sanitize(hint))
	}

	if f.Resolved == nil {
		return clierr.Auth("no apim context configured").
			WithHint("run 'gctl login apim', or set GCTL_APIM_URL and GCTL_APIM_TOKEN")
	}

	return nil
}
