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

package api

import (
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type exportOptions struct {
	file    string
	exclude []string
	force   bool
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	opts := &exportOptions{}

	cmd := &cobra.Command{
		Use:   "export <apiId>",
		Short: "Export an API definition",
		Long: `Export an API definition (JSON, or YAML with -o yaml).

Printed output is redacted: endpoint credentials, resource secrets and other
secret values print as ********, so an export saved from stdout cannot be
imported as it is (import refuses the masked values). Use -f to write the
export, with its real values, to a new file with mode 0600; gctl-ro writes the
redacted export there too.`,
		Example: `  gctl apim api export /my/api
  gctl apim api export /my/api -f my-api.json
  gctl apim api export 8a7b3c4d-1234-5678-abcd-ef0123456789 --exclude members --exclude pages`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			apiID, err := f.APIM().ResolveAPI(args[0])
			if err != nil {
				return err
			}

			return runExport(f, apiID, opts)
		},
	}

	cmd.Flags().StringArrayVar(&opts.exclude, "exclude", nil,
		"Exclude data from export: groups, members, metadata, pages, plans")
	cmd.Flags().StringVarP(&opts.file, "file", "f", "",
		"Write the export to this new file (mode 0600) with its real values; default: stdout, secrets masked")
	cmd.Flags().BoolVar(&opts.force, "force", false, "Replace the -f file if it exists (never a symbolic link)")

	return cmd
}

func runExport(f *factory.Factory, apiID string, opts *exportOptions) error {
	data, err := f.APIM().ExportAPI(apiID, opts.exclude)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if opts.file == "" {
		return p.PrintDetail(data)
	}

	return writeExport(f, apiID, data, opts)
}

// writeExport writes the export to the -f file. A file the user names keeps
// the real values; gctl-ro redacts it as it redacts stdout.
func writeExport(f *factory.Factory, apiID string, data any, opts *exportOptions) error {
	path := filepath.Clean(opts.file)

	file, err := createExportFile(path, opts.force)
	if err != nil {
		return err
	}

	if perr := printer.New(f.OutputFormat, printerOut(f, file), f.IOStreams.Err, false, false).PrintDetail(data); perr != nil {
		_ = file.Close()
		_ = os.Remove(path)

		return perr
	}

	if cerr := file.Close(); cerr != nil {
		return fmt.Errorf("failed to write %q: %w", path, cerr)
	}

	fmt.Fprintf(f.IOStreams.Err, "Exported API %s to %s (mode 0600).\n", apiID, clierr.Sanitize(path))

	return nil
}

// printerOut is the file itself for gctl, the redacting writer for gctl-ro.
func printerOut(f *factory.Factory, file *os.File) io.Writer {
	if f.ReadOnly {
		return printer.NewROWriter(file)
	}

	return file
}

// createExportFile creates a new file with mode 0600. An existing path is
// refused unless force (a regular file only); a symbolic link always is.
func createExportFile(path string, force bool) (*os.File, error) {
	info, err := os.Lstat(path)

	switch {
	case errors.Is(err, fs.ErrNotExist):
	case err != nil:
		return nil, clierr.Usage("cannot use %q: %s", clierr.Sanitize(path), err.Error())
	case info.Mode()&os.ModeSymlink != 0:
		return nil, clierr.Usage("refusing to write the export through the symbolic link %q", clierr.Sanitize(path))
	case !info.Mode().IsRegular():
		return nil, clierr.Usage("refusing to write the export to %q: not a regular file", clierr.Sanitize(path))
	case !force:
		return nil, clierr.Usage("%q already exists", clierr.Sanitize(path)).WithHint("choose a new path, or pass --force to replace it")
	default:
		if rerr := os.Remove(path); rerr != nil {
			return nil, clierr.Usage("cannot replace %q: %s", clierr.Sanitize(path), rerr.Error())
		}
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600) //nolint:gosec // the user names the output file
	if err != nil {
		return nil, clierr.Usage("cannot create %q: %s", clierr.Sanitize(path), err.Error())
	}

	return file, nil
}
