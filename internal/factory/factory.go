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

package factory

import (
	"bytes"
	"io"
	"os"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/apim"
	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/config"
	"gravitee.io/gctl/internal/gamma"
)

// IOStreams abstracts standard I/O for testability.
type IOStreams struct {
	Out io.Writer
	Err io.Writer
	In  io.Reader
}

// DefaultIOStreams returns IOStreams connected to os stdin/stdout/stderr.
func DefaultIOStreams() IOStreams {
	return IOStreams{
		Out: os.Stdout,
		Err: os.Stderr,
		In:  os.Stdin,
	}
}

// Factory is the central dependency injection container passed to all commands.
type Factory struct {
	Config            *config.Config
	Resolved          *config.ResolvedContext
	Overrides         config.Overrides
	Client            client.GraviteeClient
	apimService       apim.Service
	amService         am.Service
	aiService         gamma.Service
	automation        automation.Client
	IOStreams         IOStreams
	ContextResolveErr error
	ConfigPath        string
	Product           string
	OutputFormat      string
	// Version is the CLI version, used for the User-Agent and confirm tokens.
	Version   string
	NoHeaders bool
	Quiet     bool
	Debug     bool
	// ShowSecrets is gctl's --show-secrets: printed output keeps its secret
	// values (gctl-ro refuses the flag).
	ShowSecrets bool
	// ReadOnly is set by gctl-ro; the ai subtree then wraps the client in
	// client.ReadOnlyGuard.
	ReadOnly bool
	// InjectedClient is set only by tests that supply Client and Resolved
	// themselves. The ai hook then skips context resolution and hardened
	// client construction; it still scrubs, registers the token and installs
	// the read-only guard. Production code never sets it.
	InjectedClient bool
	// DryRun is set while an apim or am write runs under the --dry-run gctl
	// added to it (cmdutil.InstallDryRun).
	DryRun *DryRun
	// LeafTier is the base tier (gctl.io/tier) of the ai leaf being run,
	// set by the ai hook. aicmd.Confirm never lets a plan's tier fall
	// below it.
	LeafTier string
}

// APIM returns the APIM service, creating it lazily from Client + Resolved if needed.
func (f *Factory) APIM() apim.Service {
	if f.apimService != nil {
		return f.apimService
	}

	if f.Client != nil && f.Resolved != nil {
		f.apimService = apim.NewService(f.Client, f.Resolved)
	}

	return f.apimService
}

// SetAPIMService sets the APIM service (used in tests).
func (f *Factory) SetAPIMService(s apim.Service) {
	f.apimService = s
}

// AM returns the AM service, creating it lazily from Client + Resolved if needed.
func (f *Factory) AM() am.Service {
	if f.amService != nil {
		return f.amService
	}

	if f.Client != nil && f.Resolved != nil {
		f.amService = am.NewService(f.Client, f.Resolved)
	}

	return f.amService
}

// SetAMService sets the AM service (used in tests).
func (f *Factory) SetAMService(s am.Service) {
	f.amService = s
}

// AI returns the Gamma service used by gctl ai, creating it lazily from
// Client + Resolved. Its methods return redacted JSON.
func (f *Factory) AI() gamma.Service {
	if f.aiService != nil {
		return f.aiService
	}

	if f.Client != nil && f.Resolved != nil {
		f.aiService = gamma.NewService(f.Client, f.Resolved)
	}

	return f.aiService
}

// SetAIService sets the Gamma service (used in tests).
func (f *Factory) SetAIService(s gamma.Service) {
	f.aiService = s
}

// Automation returns the Automation API client, creating it lazily.
func (f *Factory) Automation() automation.Client {
	if f.automation != nil {
		return f.automation
	}

	if f.Client != nil && f.Resolved != nil {
		f.automation = automation.NewClient(f.Client, f.Resolved)
	}

	return f.automation
}

// SetAutomation sets the Automation client (used in tests).
func (f *Factory) SetAutomation(c automation.Client) {
	f.automation = c
}

// DryRun is the state of the --dry-run gctl adds to an apim or am write that
// has no plan of its own (cmdutil.InstallDryRun): the guard that holds back
// the first write, the real stdout, and the command's own output, which is
// printed only when the run held back no write.
type DryRun struct {
	Guard *client.DryRunGuard
	Out   io.Writer
	Held  bytes.Buffer
}
