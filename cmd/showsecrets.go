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
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
	"gravitee.io/gctl/internal/secretout"
)

// Secrets in printed output. Both binaries redact everything they print
// (printer.ROWriter). gctl's --show-secrets turns that off for one run; when
// GCTL_AGENT is set, the run's stdout goes to a new 0600 file instead (the
// one rule for secrets in output: a secret leaves gctl only through a file)
// and only that file's path is printed. stderr stays redacted for an agent.

const showSecretsFlag = "show-secrets"

const showSecretsHelp = "Print secret values in clear instead of masking them (dangerous; with GCTL_AGENT set, " +
	"stdout goes to a new 0600 file under ~/.gctl/secrets and only its path is printed)"

// addShowSecretsFlag registers --show-secrets on the gctl root and declares
// it an escalation to dangerous.
func addShowSecretsFlag(cmd *cobra.Command, f *factory.Factory) {
	cmd.PersistentFlags().BoolVar(&f.ShowSecrets, showSecretsFlag, false, showSecretsHelp)
	cmdmeta.FlagEscalates(cmd.PersistentFlags(), showSecretsFlag, cmdmeta.TierDangerous)
}

// secureStreams wraps the factory's stdout and stderr in the redacting
// writers: always for gctl-ro, unless --show-secrets for gctl.
func secureStreams(f *factory.Factory, ro bool) {
	if ro {
		f.IOStreams.Out, f.IOStreams.Err = printer.NewROWriter(f.IOStreams.Out), printer.NewROWriter(f.IOStreams.Err)

		return
	}

	agent := func() bool { return os.Getenv(aicmd.EnvAgent) != "" }
	out := &agentOutput{out: f.IOStreams.Out, on: func() bool { return f.ShowSecrets && agent() }}

	f.IOStreams.Out = printer.NewRedactWriter(out, func() bool { return f.ShowSecrets })
	f.IOStreams.Err = printer.NewRedactWriter(f.IOStreams.Err, func() bool { return f.ShowSecrets && !agent() })
}

// agentOutput sends stdout to a new 0600 file while on reports true
// (--show-secrets under GCTL_AGENT); the file is created at the first write,
// so a run that prints nothing leaves no file.
type agentOutput struct {
	out  io.Writer
	on   func() bool
	file *os.File
	err  error
	path string
	id   string
	n    int
}

// Unwrap returns the real stdout.
func (a *agentOutput) Unwrap() io.Writer { return a.out }

// Write implements io.Writer.
func (a *agentOutput) Write(p []byte) (int, error) {
	if !a.on() {
		return a.out.Write(p)
	}

	if a.err != nil {
		return 0, a.err
	}

	if a.file == nil {
		file, path, err := secretout.CreateAutoFile("output", a.id)
		if err != nil {
			a.err = err

			return 0, err
		}

		a.file, a.path = file, path
	}

	n, err := a.file.Write(p)
	a.n += n

	return n, err
}

// finish closes the file and prints its path and size on stdout
// ({path, bytes}) and a note on stderr. It reports false when nothing was
// written to a file.
func (a *agentOutput) finish(errOut io.Writer) bool {
	if a.file == nil {
		return false
	}

	_ = a.file.Close()
	a.file = nil

	data, _ := json.Marshal(map[string]any{"path": a.path, "bytes": a.n})
	_, _ = fmt.Fprintf(a.out, "%s\n", data)
	_, _ = fmt.Fprintf(errOut, "Note: the output was written to %s (mode 0600) because GCTL_AGENT is set; "+
		"its secrets are not printed.\n", clierr.Sanitize(a.path))

	return true
}

// findAgentOutput returns the agentOutput below w, or nil.
func findAgentOutput(w io.Writer) *agentOutput {
	for w != nil {
		if a, ok := w.(*agentOutput); ok {
			return a
		}

		u, ok := w.(printer.Unwrapper)
		if !ok {
			return nil
		}

		w = u.Unwrap()
	}

	return nil
}

// asksShowSecrets reports whether argv gives --show-secrets (in any form)
// before a "--".
func asksShowSecrets(args []string) bool {
	for _, a := range args {
		if a == "--" {
			return false
		}

		if a == "--"+showSecretsFlag || strings.HasPrefix(a, "--"+showSecretsFlag+"=") {
			return true
		}
	}

	return false
}

// refuseShowSecretsRO is gctl-ro's answer to --show-secrets: a usage error
// (exit 2) before anything runs.
func refuseShowSecretsRO(f *factory.Factory, cmd *cobra.Command, args []string) int {
	target, _, _ := cmd.Find(args)

	err := clierr.Usage("gctl-ro never prints secrets: --%s is not available", showSecretsFlag).
		WithHint("read with gctl-ro as it is (secrets masked), or ask a human to run the full gctl")

	return renderContractError(f, target, err, args)
}
