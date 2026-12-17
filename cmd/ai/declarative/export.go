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

package declarative

import (
	"errors"
	"os"
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/apply"
	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type exportOpts struct {
	format      string
	out         string
	parent      string
	fromConsole string
	hrid        string
	force       bool
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	opts := &exportOpts{}

	cmd := &cobra.Command{
		Use:   "export (<Kind> <hrid> | --from-console <type> <id>)",
		Short: "Export a declared resource as a manifest",
		Long: `Export one object as a manifest that apply accepts: a GKO-compatible manifest (--format gko,
the default) or a bare spec (--format spec), YAML unless -o json.

<Kind> <hrid> reads an Automation-managed object (or a gctl reconcile kind by its natural key).
--from-console <type> <id> reads a console-made object (llm-proxy, mcp-proxy, a2a-proxy, provider,
workflow-tool, guardrail) through the module API and translates it, best effort.

The export is always redacted: each masked secret is replaced with a valueFrom.env placeholder
named after the object and the field, SECRET_<KIND>_<HRID>_<PATH> (for example
SECRET_MCP_PROXY_ORDERS_PROXY_UPSTREAMAUTH_TOKEN; a name over 120 characters is cut and ends with
a hash), and named in a warning; set those variables, or put secret:// references there, before
applying. apply refuses a SECRET_ variable that feeds two objects. A plan without an hrid gets
one from its name (lower case, unique within the API) and loses its source id, so a Subscription
can reference it with planHrid; a warning lists the derived hrids. A lifecycle state is exported as is: applying the manifest later sets it again.
Automation never adopts a console object, so applying a --from-console export creates a second
object. --hrid names an exported Automation object (llm-proxy, a2a-proxy, mcp-proxy); the
reconcile kinds (provider, workflow-tool, guardrail) are keyed by their name or slug,
which --hrid does not change. -f <file> writes a new file with mode 0600 (never through a symlink;
--force to replace an existing file).`,
		Example: `gctl ai export ApiV4Definition my-llm-proxy
gctl ai export --from-console llm-proxy 6c530064-0b2c-4004-9300-640b2ca00499 -f llm.yaml
gctl ai export Subscription my-sub --parent my-api -o json`,
		Args: aicmd.MaximumArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return runExport(f, opts, args)
		},
	}

	cmd.Flags().StringVar(&opts.format, "format", "gko", "Manifest shape: gko or spec")
	cmd.Flags().StringVarP(&opts.out, "filename", "f", "-", "Write to this new file (- for stdout)")
	cmd.Flags().StringVar(&opts.parent, "parent", "", "Parent hrid of a nested kind (apiHrid or portalHrid)")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Replace an existing -f file")
	cmd.Flags().StringVar(&opts.fromConsole, "from-console", "",
		"Export a console-made object of this type: "+strings.Join(apply.ConsoleTypes, ", ")+" (then give its id)")
	cmd.Flags().StringVar(&opts.hrid, "hrid", "", "hrid of the exported manifest (--from-console; default: from the name)")
	cmdmeta.FlagEnum(cmd, "format", "gko", "spec")

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceAutomation, cmdmeta.SurfaceGamma)

	return cmd
}

func runExport(f *factory.Factory, opts *exportOpts, args []string) error {
	if opts.format != "gko" && opts.format != "spec" {
		return clierr.Usage("--format must be gko or spec, got %q", clierr.Sanitize(opts.format))
	}

	var (
		x   *apply.Export
		err error
	)

	switch {
	case opts.fromConsole != "" && len(args) == 1:
		x, err = apply.FromConsole(f.Automation(), opts.fromConsole, args[0], opts.hrid)
	case opts.fromConsole == "" && len(args) == 2:
		x, err = apply.ExportObject(f.Automation(), args[0], opts.parent, args[1])
	default:
		return clierr.Usage("give <Kind> <hrid>, or --from-console <type> <id>").
			WithHint("run 'gctl ai export --help' for usage")
	}

	if err != nil {
		return err
	}

	p := aicmd.NewPrinter(f)
	for _, w := range x.Warnings {
		p.Warn("%s", aicmd.Cell(w))
	}

	var data []byte

	if p.Format() == printer.FormatJSON {
		data, err = aicmd.EncodeJSON(x.Manifest(opts.format))
	} else {
		data, err = aicmd.EncodeYAML(x.Manifest(opts.format))
	}

	if err != nil {
		return err
	}

	if opts.out == "-" {
		if p.Format() == printer.FormatID {
			// the key comes from the server or --hrid; print it raw
			// only when it is safe to.
			if client.ValidatePrintableID(x.Key) != nil {
				p.Warn("the exported key is not printable as an id; use -o yaml or -o json")

				return nil
			}

			_, err = f.IOStreams.Out.Write([]byte(x.Key + "\n"))

			return err
		}

		if f.Quiet {
			return nil
		}

		_, err = f.IOStreams.Out.Write(data)

		return err
	}

	if err := writeNewFile(opts.out, data, opts.force); err != nil {
		return err
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: x.Key, Status: "exported", Fields: map[string]any{
		"path": opts.out, "bytes": len(data), "kind": x.Kind,
	}})
}

// writeNewFile writes data to path with mode 0600: O_EXCL unless force, and
// never through a symlink.
func writeNewFile(path string, data []byte, force bool) error {
	if fi, err := os.Lstat(path); err == nil {
		if fi.Mode()&os.ModeSymlink != 0 {
			return clierr.Usage("%s is a symlink: refusing to write through it", path)
		}

		if !force {
			return clierr.Conflict("%s exists", path).WithHint("pass --force to replace it")
		}

		if !fi.Mode().IsRegular() {
			return clierr.Usage("%s is not a regular file", path)
		}

		if err := os.Remove(path); err != nil {
			return clierr.New(clierr.CodeError, "cannot replace %s", path)
		}
	}

	fd, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user names the output
	if err != nil {
		if errors.Is(err, os.ErrExist) {
			return clierr.Conflict("%s exists", path).WithHint("pass --force to replace it")
		}

		return clierr.New(clierr.CodeError, "cannot create %s", path)
	}

	_, werr := fd.Write(data)
	cerr := fd.Close()

	if werr != nil || cerr != nil {
		return clierr.New(clierr.CodeError, "cannot write %s", path)
	}

	return nil
}
