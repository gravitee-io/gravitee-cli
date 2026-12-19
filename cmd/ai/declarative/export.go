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
	"path/filepath"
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
	dir         string
	force       bool
	all         bool
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	opts := &exportOpts{}

	cmd := &cobra.Command{
		Use:   "export (<Kind> <hrid> | --from-console <type> <id> | --all -d <dir>)",
		Short: "Export a declared resource as a manifest",
		Long: `Export one object as a manifest that apply accepts: a GKO-compatible manifest (--format gko,
the default) or a bare spec (--format spec), YAML unless -o json.

<Kind> <hrid> reads an Automation-managed object (or a gctl reconcile kind by its natural key).
--from-console <type> <id> reads a console-made object through the management or module API and
translates it, best effort: llm-proxy, a2a-proxy and api (any v4 API) give an ApiV4Definition,
mcp-proxy an McpProxy, application an Application (not an agent application: its owner, members
and metadata are not exported), subscription a Subscription (--parent <apiId>; it names its API,
plan and application by the hrids their own exports carry; API keys are never exported, a note in
the manifest says so; a metadata value under a credential-named key, or one of 12 characters or
more without a space, becomes a SECRET_ placeholder), mcp-server a CatalogMcpServer (its stored credential becomes a SECRET_
placeholder; tools are discovered again from the endpoint), authz-policy an AuthzPolicy (applying
it deploys it) and authz-entity <entityId> an AuthzEntity (attributes the module reserves, with a
leading _, are not exported), and provider, workflow-tool and guardrail their gctl kinds.

The export is always redacted: each masked secret is replaced with a valueFrom.env placeholder
named after the object and the field, SECRET_<KIND>_<HRID>_<PATH> (for example
SECRET_MCP_PROXY_ORDERS_PROXY_UPSTREAMAUTH_TOKEN; a name over 120 characters is cut and ends with
a hash), and named in a warning; set those variables, or put secret:// references there, before
applying. apply refuses a SECRET_ variable that feeds two objects. An AuthProfile's credentials are
never returned, so its export reads them whole from SECRET_AUTH_PROFILE_<NAME>_CREDENTIALS, which
holds the credentials object as JSON ({"type":"bearer","token":"<token>"} for a bearer token); or give
each credentials field its own valueFrom {env|file}. A plan without an hrid gets
one from its name (lower case, unique within the API) and loses its source id, so a Subscription
can reference it with planHrid; a warning lists the derived hrids. Documentation pages lose their
source ids the same way (a parentId becomes the parent page's parentHrid). An hrid derived for an
aim or authz kind (CatalogMcpServer, McpProxy, AuthzEntity, AuthzPolicy) has no '.', which those
modules refuse: entity id policy.read is exported as policy-read. A lifecycle state is exported as is: applying the manifest later sets it again.
Automation never adopts a console object, so applying a --from-console export creates a second
object. --hrid names an exported Automation object (default: from its name); the
reconcile kinds (provider, workflow-tool, guardrail) are keyed by their name or slug,
which --hrid does not change. -f <file> writes a new file with mode 0600 (never through a symlink;
--force to replace an existing file).

--all -d <dir> exports every object it can list, console-made or Automation-managed: auth profiles,
providers, applications, authz entities (not those synced from the AI catalog or AM) and policies,
catalog MCP servers, guardrails, v4 APIs (MCP proxies included), workflow tools, subscriptions (not
closed or rejected ones) and the edge configuration. It writes one manifest per object in one folder
per kind, named by apply order (05-application, 70-api-v4-definition, ...), and a README.md that lists
the objects, every SECRET_ placeholder (marked "JSON object" when its value is a whole object as JSON,
also named in jsonPlaceholders with -o json), every warning and everything it skipped. Subscriptions name the
exported hrids of their API, plan and application; two objects that derive the same hrid are told
apart by their source id, and a placeholder that reads the same as another object's once sanitised
(hrids grok.proxy and grok_proxy) ends with a hash. It only reads and never stops on one object: an object it cannot read or
translate, a kind it cannot list and a console object with no declarative kind is listed as skipped,
with the reason, and the command still exits 0. apply -f <dir> reads the folders.`,
		Example: `gctl ai export ApiV4Definition my-llm-proxy
gctl ai export --from-console llm-proxy 6c530064-0b2c-4004-9300-640b2ca00499 -f llm.yaml
gctl ai export --from-console application 96213a18-a211-4cdc-9de6-032373a1288f
gctl ai export --from-console subscription 5b0d6a3e-2f4c-4d7e-9a1b-3c5d7e9f1a2b --parent 6c530064-0b2c-4004-9300-640b2ca00499
gctl ai export Subscription my-sub --parent my-api -o json
gctl ai export --all -d ./bundle`,
		Args: aicmd.MaximumArgs(2),
		RunE: func(_ *cobra.Command, args []string) error {
			return runExport(f, opts, args)
		},
	}

	cmd.Flags().StringVar(&opts.format, "format", "gko", "Manifest shape: gko or spec")
	cmd.Flags().StringVarP(&opts.out, "filename", "f", "-", "Write to this new file (- for stdout)")
	cmd.Flags().StringVar(&opts.parent, "parent", "",
		"Parent hrid of a nested kind (apiHrid or portalHrid), or the API id of --from-console subscription")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Replace an existing -f file")
	cmd.Flags().StringVar(&opts.fromConsole, "from-console", "",
		"Export a console-made object of this type: "+strings.Join(apply.ConsoleTypes, ", ")+" (then give its id)")
	cmd.Flags().StringVar(&opts.hrid, "hrid", "", "hrid of the exported manifest (--from-console; default: from the name)")
	cmd.Flags().BoolVar(&opts.all, "all", false, "Export every object it can list into -d <dir>, one file per object")
	cmd.Flags().StringVarP(&opts.dir, "dir", "d", "", "Directory --all writes into (created with mode 0700)")
	cmdmeta.FlagEnum(cmd, "format", "gko", "spec")

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceAutomation, cmdmeta.SurfaceGamma)

	return cmd
}

func runExport(f *factory.Factory, opts *exportOpts, args []string) error {
	if opts.format != "gko" && opts.format != "spec" {
		return clierr.Usage("--format must be gko or spec, got %q", clierr.Sanitize(opts.format))
	}

	if opts.all || opts.dir != "" {
		return runExportAll(f, opts, args)
	}

	x, err := exportOne(f, opts, args)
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

// exportOne reads the one object the arguments name.
func exportOne(f *factory.Factory, opts *exportOpts, args []string) (*apply.Export, error) {
	switch {
	case opts.fromConsole != "" && len(args) == 1:
		return apply.FromConsole(f.Automation(), opts.fromConsole, opts.parent, args[0], opts.hrid)
	case opts.fromConsole == "" && len(args) == 2:
		return apply.ExportObject(f.Automation(), args[0], opts.parent, args[1])
	default:
		return nil, clierr.Usage("give <Kind> <hrid>, --from-console <type> <id>, or --all -d <dir>").
			WithHint("run 'gctl ai export --help' for usage")
	}
}

// runExportAll writes every object ExportAll exports into opts.dir, one
// file per object, plus README.md, and reports what it skipped.
func runExportAll(f *factory.Factory, opts *exportOpts, args []string) error {
	switch {
	case !opts.all:
		return clierr.Usage("-d applies to --all only")
	case opts.dir == "":
		return clierr.Usage("--all needs -d <dir>")
	case len(args) > 0 || opts.fromConsole != "" || opts.parent != "" || opts.hrid != "" || opts.out != "-":
		return clierr.Usage("--all takes no arguments and no --from-console, --parent, --hrid or -f")
	}

	if err := os.MkdirAll(opts.dir, 0o700); err != nil {
		return clierr.Usage("cannot create directory %s", opts.dir)
	}

	b := apply.ExportAll(f.Automation(), f.AI())
	p := aicmd.NewPrinter(f)

	for _, it := range b.Items {
		data, err := aicmd.EncodeYAML(it.X.Manifest(opts.format))
		if err != nil {
			return err
		}

		path := filepath.Join(opts.dir, filepath.FromSlash(it.File))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return clierr.Usage("cannot create directory %s", filepath.Dir(path))
		}

		if err := writeNewFile(path, data, opts.force); err != nil {
			return err
		}
	}

	readme := filepath.Join(opts.dir, "README.md")
	if err := writeNewFile(readme, b.README(), opts.force); err != nil {
		return err
	}

	warnSkipped(p, b.Skipped, readme)

	placeholders := b.Placeholders()
	fields := map[string]any{"dir": opts.dir, "readme": readme, "objects": len(b.Items),
		"placeholders": len(placeholders), "skipped": len(b.Skipped), "next": "gctl ai diff -f " + opts.dir}

	if p.Format() == printer.FormatJSON || p.Format() == printer.FormatYAML {
		names := make([]string, 0, len(placeholders))
		jsonNames := []string{}

		for _, ph := range placeholders {
			names = append(names, ph.Env)

			if ph.JSON {
				jsonNames = append(jsonNames, ph.Env)
			}
		}

		// jsonPlaceholders: the placeholders whose value is an object as
		// JSON, so a caller need not match on the name.
		fields["placeholders"], fields["jsonPlaceholders"], fields["skipped"] = names, jsonNames, b.Skipped
	}

	return aicmd.PrintAction(f, aicmd.Action{ID: opts.dir, Status: "exported", Fields: fields})
}

// skipGroup is the size from which skipped objects of one kind with one
// reason share a stderr line.
const skipGroup = 4

// warnSkipped names every skipped object on stderr (one line per object,
// or one per kind and reason when there are many), then the kinds that are
// never walked. README.md and the JSON output list each one.
func warnSkipped(p *aicmd.Printer, skipped []apply.Skipped, readme string) {
	var kinds []string

	count := map[string]int{}

	for _, s := range skipped {
		if !s.WholeKind {
			count[s.Kind+"\x00"+s.Reason]++
		}
	}

	for _, s := range skipped {
		key := s.Kind + "\x00" + s.Reason

		switch n := count[key]; {
		case s.WholeKind:
			kinds = append(kinds, s.Kind)
		case n >= skipGroup:
			p.Warn("skipped %d %s objects: %s (see %s)", n, aicmd.Cell(s.Kind), aicmd.Cell(s.Reason), readme)
			count[key] = 0
		case n > 0:
			p.Warn("skipped %s: %s", aicmd.Cell(strings.Join(strings.Fields(s.Kind+" "+s.Name+" "+s.ID), " ")), aicmd.Cell(s.Reason))
		}
	}

	if len(kinds) > 0 {
		p.Warn("not exported (see skipped in %s): %s", readme, aicmd.Cell(strings.Join(kinds, ", ")))
	}
}
