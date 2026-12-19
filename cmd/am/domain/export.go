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

package domain

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strings"

	"github.com/spf13/cobra"
	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

const pageSize = 100

type domainDocument struct {
	Kind              string           `json:"kind" yaml:"kind"`
	Version           int              `json:"version" yaml:"version"`
	Domain            map[string]any   `json:"domain" yaml:"domain"`
	IdentityProviders []map[string]any `json:"identityProviders,omitempty" yaml:"identityProviders,omitempty"`
	Certificates      []map[string]any `json:"certificates,omitempty" yaml:"certificates,omitempty"`
	Factors           []map[string]any `json:"factors,omitempty" yaml:"factors,omitempty"`
	Scopes            []map[string]any `json:"scopes,omitempty" yaml:"scopes,omitempty"`
	Roles             []map[string]any `json:"roles,omitempty" yaml:"roles,omitempty"`
	Applications      []map[string]any `json:"applications,omitempty" yaml:"applications,omitempty"`
}

const (
	documentKind    = "gctl.am.domain"
	documentVersion = 1
	maskedValue     = "********"
)

var serverFields = []string{"createdAt", "updatedAt", "referenceId", "referenceType", "domain", "version", "expiresAt", "metadata", "dataPlaneId", "systemClusterRestricted"}

func newExportCmd(f *factory.Factory) *cobra.Command {
	var file string

	cmd := &cobra.Command{
		Use:   "export <domainID>",
		Short: "Export a domain and its resources to a file that 'domain apply' reads",
		Long: `Export a domain's settings, identity providers, certificates, factors, scopes,
roles and applications. System scopes and roles that AM creates itself are left
out. The default certificate stays in the file, so 'domain apply' can map an
application's certificate to the default certificate of the target domain.

Groups and flows are not exported.

AM masks some secrets as ******** in its responses, so the export holds the
masked value. gctl also redacts what it prints: an export to stdout masks every
secret-shaped value (unless --show-secrets), while an export written with
-f <file> keeps the values AM returned (gctl-ro redacts the file too).
'domain apply' keeps a secret that AM masked when it updates a resource and
refuses to send one that only gctl masked; it needs the real value to create a
resource: replace the masked values before you apply the file to another domain
or stack.

The output is JSON, or YAML when the --file name ends in .yaml or .yml.`,
		Example: `  gctl am domain export my-domain-id -f fixture.yaml
  gctl am domain export my-domain-id -f fixture.json
  # stdout is redacted by gctl: for reading, not for 'domain apply'
  gctl am domain export my-domain-id`,
		Args: cobra.ExactArgs(1),
		RunE: func(_ *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			doc, err := exportDomain(f.AM(), args[0])
			if err != nil {
				return err
			}
			fmt.Fprintln(f.IOStreams.Err, "Note: groups and flows are not exported.")

			return writeDocument(f, doc, file)
		},
	}

	cmd.Flags().StringVarP(&file, "file", "f", "", "Output file (default: stdout)")

	return cmd
}

func exportDomain(svc am.Service, domainID string) (*domainDocument, error) {
	domainData, err := svc.GetDomain(domainID)
	if err != nil {
		return nil, err
	}

	doc := &domainDocument{Kind: documentKind, Version: documentVersion}
	if doc.Domain, err = toMap(domainData); err != nil {
		return nil, err
	}
	dataPlaneID := doc.Domain["dataPlaneId"]
	stripFields(doc.Domain, "id", "hrid", "master")
	stripFields(doc.Domain, serverFields...)
	doc.Domain["dataPlaneId"] = dataPlaneID

	if doc.IdentityProviders, err = listAndFetch("identity providers",
		func() ([]json.RawMessage, error) { return svc.ListIdentityProviders(domainID, false) },
		func(id string) (json.RawMessage, error) { return svc.GetIdentityProvider(domainID, id) }); err != nil {
		return nil, err
	}

	if doc.Certificates, err = listAndFetch("certificates",
		func() ([]json.RawMessage, error) { return svc.ListCertificates(domainID) },
		func(id string) (json.RawMessage, error) { return svc.GetCertificate(domainID, id) }); err != nil {
		return nil, err
	}

	if doc.Factors, err = listAndFetch("factors",
		func() ([]json.RawMessage, error) { return svc.ListFactors(domainID) },
		func(id string) (json.RawMessage, error) { return svc.GetFactor(domainID, id) }); err != nil {
		return nil, err
	}

	scopes, err := am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
		return svc.ListScopes(domainID, am.ListScopesParams{Page: page, PerPage: pageSize})
	}, pageSize)
	if err != nil {
		return nil, fmt.Errorf("scopes: %w", err)
	}
	if doc.Scopes, err = toMaps(scopes); err != nil {
		return nil, err
	}
	doc.Scopes = withoutSystem(doc.Scopes)

	if doc.Roles, err = listAndFetch("roles",
		func() ([]json.RawMessage, error) {
			return am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
				return svc.ListRoles(domainID, am.ListRolesParams{Page: page, PerPage: pageSize})
			}, pageSize)
		},
		func(id string) (json.RawMessage, error) { return svc.GetRole(domainID, id) }); err != nil {
		return nil, err
	}
	doc.Roles = withoutSystem(doc.Roles)

	if doc.Applications, err = listAndFetch("applications",
		func() ([]json.RawMessage, error) {
			return am.FetchAllPages(func(page int) (*am.PaginatedResponse, error) {
				return svc.ListApplications(domainID, am.ListApplicationsParams{Page: page, PerPage: pageSize})
			}, pageSize)
		},
		func(id string) (json.RawMessage, error) { return svc.GetApplication(domainID, id) }); err != nil {
		return nil, err
	}

	for _, kind := range [][]map[string]any{doc.IdentityProviders, doc.Certificates, doc.Factors, doc.Scopes, doc.Roles, doc.Applications} {
		for _, item := range kind {
			stripFields(item, serverFields...)
		}
	}
	for _, app := range doc.Applications {
		stripFields(app, "secrets", "secretSettings")
	}

	return doc, nil
}

func listAndFetch(label string, list func() ([]json.RawMessage, error), get func(id string) (json.RawMessage, error)) ([]map[string]any, error) {
	items, err := list()
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}
	out, err := fetchEach(items, get)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", label, err)
	}

	return out, nil
}

// fetchEach reads each listed item again by id, because AM list responses
// leave out fields such as an application's settings.
func fetchEach(items []json.RawMessage, get func(id string) (json.RawMessage, error)) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		var ref struct {
			ID string `json:"id"`
		}
		if err := json.Unmarshal(item, &ref); err != nil {
			return nil, err
		}

		data, err := get(ref.ID)
		if err != nil {
			return nil, err
		}

		m, err := toMap(data)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}

	return out, nil
}

func toMap(data []byte) (map[string]any, error) {
	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("failed to parse response: %w", err)
	}

	return m, nil
}

func toMaps(items []json.RawMessage) ([]map[string]any, error) {
	out := make([]map[string]any, 0, len(items))
	for _, item := range items {
		m, err := toMap(item)
		if err != nil {
			return nil, err
		}
		out = append(out, m)
	}

	return out, nil
}

func withoutSystem(items []map[string]any) []map[string]any {
	out := items[:0]
	for _, item := range items {
		if system, _ := item["system"].(bool); !system {
			out = append(out, item)
		}
	}

	return out
}

func stripFields(m map[string]any, keys ...string) {
	for _, key := range keys {
		delete(m, key)
	}
}

func isYAMLFile(path string) bool {
	ext := strings.ToLower(filepath.Ext(path))
	return ext == ".yaml" || ext == ".yml"
}

func writeDocument(f *factory.Factory, doc *domainDocument, file string) error {
	var data any = doc
	if f.ReadOnly {
		// gctl-ro: the file is output too, so it gets the same redaction as
		// stdout.
		data, _ = printer.RedactForRO(doc)
	}

	var (
		out []byte
		err error
	)
	if isYAMLFile(file) {
		out, err = yaml.Marshal(data)
	} else {
		out, err = json.MarshalIndent(data, "", "  ")
		out = append(out, '\n')
	}
	if err != nil {
		return err
	}

	if file == "" {
		_, err = f.IOStreams.Out.Write(out)
		return err
	}

	if err := writeExportFile(filepath.Clean(file), out, f.ReadOnly); err != nil {
		return err
	}

	fmt.Fprintf(f.IOStreams.Err, "Exported domain to %s.\n", file)

	return nil
}

// writeExportFile writes the export with mode 0600. gctl-ro never replaces an
// existing file (O_EXCL): a read-only binary must not clobber local files.
// gctl keeps overwriting, as before.
func writeExportFile(path string, out []byte, readOnly bool) error {
	if !readOnly {
		return os.WriteFile(path, out, 0o600)
	}

	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if err != nil {
		if errors.Is(err, fs.ErrExist) {
			return fmt.Errorf("%s already exists: gctl-ro does not overwrite files; choose a new file name", path)
		}

		return err
	}

	if _, err := file.Write(out); err != nil {
		_ = file.Close()

		return err
	}

	return file.Close()
}
