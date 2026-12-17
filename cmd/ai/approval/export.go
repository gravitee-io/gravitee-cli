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

package approval

import (
	"encoding/json"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// ExportResult is what `approval export` prints: never the rows themselves.
type ExportResult struct {
	Path  string `json:"path"`
	Bytes int    `json:"bytes"`
	Rows  int    `json:"rows"`
}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var (
		qf    queryFlags
		out   string
		force bool
	)

	cmd := &cobra.Command{
		Use:   "export",
		Short: "Export approval requests to a file",
		Long: "Export the approval requests you may see (at most 10000, JSON, redacted) to a new file (mode 0600). " +
			"stdout carries only {path, bytes, rows}. Not available in gctl-ro: it bulk-exports caller identities.",
		Example: `  gctl ai approval export -f approvals.json --status REJECTED
  gctl ai approval export -f approvals.json --force`,
		Args: aicmd.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := qf.validate(); err != nil {
				return err
			}

			if err := leaf.CheckOutput(out, force); err != nil {
				return err
			}

			data, err := f.AI().ExportApprovals(qf.q)
			if err != nil {
				return err
			}

			var rows []json.RawMessage
			_ = json.Unmarshal(data, &rows)

			n, err := leaf.WriteFile(out, data, force)
			if err != nil {
				return err
			}

			return aicmd.NewPrinter(f).Value(ExportResult{Path: out, Bytes: n, Rows: len(rows)})
		},
	}

	qf.add(cmd)
	cmd.Flags().StringVarP(&out, "file", "f", "", "Output file (required; created with mode 0600)")
	cmd.Flags().BoolVar(&force, "force", false, "Overwrite an existing file")
	_ = cmd.MarkFlagRequired("file")
	cmdmeta.ExcludeFromRO(cmd)

	return readLeaf(cmd)
}
