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

// Package apply is the declarative engine behind `gctl ai apply|diff|delete`:
// it loads manifests (GKO or bare Automation shape, and the gctl
// client-reconcile kinds), orders them, compares them with the server, plans
// the tier of the change and runs it.
package apply

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"gopkg.in/yaml.v3"

	"gravitee.io/gctl/internal/automation"
	"gravitee.io/gctl/internal/clierr"
)

// GctlAPIVersion is the apiVersion of the client-reconcile kinds.
const GctlAPIVersion = "gctl.gravitee.io/v1alpha1"

// Doc is one loaded manifest document.
type Doc struct {
	// Body is what is sent: the Automation spec, or the reconcile body. It
	// is also what is compared with the server state (subset compare).
	Body       map[string]any
	auto       *automation.Kind
	rec        *ReconcileKind
	Source     string // file#index, for messages
	Dir        string // directory of the source file ("" for stdin)
	APIVersion string
	Kind       string
	Shape      string // "gko" or "spec"
	Name       string // metadata.name (GKO) or the natural key
	Hrid       string // Automation hrid, or the reconcile natural key
	Parent     string // parent hrid of a nested Automation kind
}

// AutomationKind returns the Automation kind, or nil for a reconcile kind.
func (d *Doc) AutomationKind() *automation.Kind { return d.auto }

// ReconcileKind returns the reconcile kind, or nil for an Automation kind.
func (d *Doc) ReconcileKind() *ReconcileKind { return d.rec }

// Rank is the apply order of the doc's kind.
func (d *Doc) Rank() int {
	if d.auto != nil {
		return d.auto.Rank
	}

	return d.rec.Rank
}

// Ref returns the Automation ref of the doc.
func (d *Doc) Ref() automation.Ref {
	return automation.Ref{Kind: d.auto, Parent: d.Parent, Hrid: d.Hrid}
}

// ID renders the doc as Kind/[parent/]key.
func (d *Doc) ID() string {
	if d.Parent != "" {
		return d.Kind + "/" + d.Parent + "/" + d.Hrid
	}

	return d.Kind + "/" + d.Hrid
}

// Finding is a gctl-authored lint result (APPLY-00x, GAPL-0xx).
type Finding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // "error" or "warning"
	Source   string `json:"source,omitempty"`
	Message  string `json:"message"`
	// Accepted marks a lint error that --lint=warn reports as a warning.
	Accepted bool `json:"accepted,omitempty"`
}

// Set is a loaded manifest set.
type Set struct {
	Docs     []*Doc
	Warnings []Finding
}

// LoadOptions change how Load reads a directory.
type LoadOptions struct {
	// Recursive reads the sub-directories of a directory too (files sorted
	// by path; directories whose name starts with a dot and symlinked
	// directories are skipped).
	Recursive bool
}

// Load reads every -f value: a file, a directory (its own
// *.yaml|*.yml|*.json files, sorted) or "-" for stdin. Every refusal is a
// *clierr.Error raised before any HTTP call.
func Load(paths []string, stdin io.Reader) (*Set, error) {
	return LoadWith(paths, stdin, LoadOptions{})
}

// LoadWith is Load with options (apply and diff read directories
// recursively).
func LoadWith(paths []string, stdin io.Reader, opts LoadOptions) (*Set, error) {
	if len(paths) == 0 {
		return nil, clierr.Usage("no manifest given").WithHint("pass -f <file|dir|->")
	}

	set := &Set{}
	l := &loader{set: set, recursive: opts.Recursive}

	for _, p := range paths {
		if err := l.addPath(p, stdin); err != nil {
			return nil, err
		}
	}

	if len(set.Docs) == 0 {
		e := clierr.Usage("the manifests hold no document")
		if l.skippedDirs {
			e = e.WithHint("the directory holds sub-directories: read them too without --no-recursive")
		}

		return nil, e
	}

	if err := checkDuplicates(set.Docs); err != nil {
		return nil, err
	}

	if err := checkPlaceholders(set.Docs); err != nil {
		return nil, err
	}

	if err := checkPlanRefs(set.Docs); err != nil {
		return nil, err
	}

	return set, nil
}

type loader struct {
	set         *Set
	bytesRead   int64
	stdinUsed   bool
	recursive   bool
	skippedDirs bool
}

func (l *loader) addPath(p string, stdin io.Reader) error {
	if strings.Contains(p, "://") {
		return clierr.Usage("-f takes a local file, directory or -, not a URL").
			WithHint("download the manifest first; gctl never fetches manifests over the network")
	}

	if p == "-" {
		if l.stdinUsed {
			return clierr.Usage("-f - may be given once")
		}

		l.stdinUsed = true

		data, err := l.read(stdin)
		if err != nil {
			return err
		}

		return l.parse(data, "stdin", "")
	}

	info, err := os.Stat(p)
	if err != nil {
		return clierr.Usage("cannot read %q", p).WithHint("check the -f path")
	}

	if !info.IsDir() {
		return l.addFile(p)
	}

	files, err := l.dirFiles(p)
	if err != nil {
		return err
	}

	for _, f := range files {
		name, rerr := filepath.Rel(p, f)
		if rerr != nil {
			name = filepath.Base(f)
		}

		if err := l.addNamedFile(f, filepath.ToSlash(name)); err != nil {
			return err
		}
	}

	return nil
}

// dirFiles lists the manifest files of root, sorted by path: its own, or,
// when recursive, those of its sub-directories too. A
// directory whose name starts with a dot (.git) is skipped, and WalkDir
// does not follow a symlinked directory.
func (l *loader) dirFiles(root string) ([]string, error) {
	var files []string

	err := filepath.WalkDir(root, func(path string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}

		if e.IsDir() {
			switch {
			case path == root:
				return nil
			case !l.recursive:
				l.skippedDirs = true

				return filepath.SkipDir
			case strings.HasPrefix(e.Name(), "."):
				return filepath.SkipDir
			}

			return nil
		}

		if ext := strings.ToLower(filepath.Ext(e.Name())); ext == ".yaml" || ext == ".yml" || ext == ".json" {
			files = append(files, path)
		}

		return nil
	})
	if err != nil {
		return nil, clierr.Usage("cannot read directory %q", root)
	}

	sort.Strings(files)

	return files, nil
}

func (l *loader) addFile(p string) error {
	return l.addNamedFile(p, filepath.Base(p))
}

// addNamedFile reads p; name is how messages and items show the source
// (the path below the -f directory).
func (l *loader) addNamedFile(p, name string) error {
	f, err := os.Open(p) //nolint:gosec // the user names the manifest file
	if err != nil {
		return clierr.Usage("cannot read %q", p)
	}
	defer f.Close()

	data, err := l.read(f)
	if err != nil {
		return err
	}

	return l.parse(data, name, filepath.Dir(p))
}

// read enforces the total size limit across every input.
func (l *loader) read(r io.Reader) ([]byte, error) {
	data, err := io.ReadAll(io.LimitReader(r, MaxManifestBytes-l.bytesRead+1))
	if err != nil {
		return nil, clierr.Usage("cannot read the manifest")
	}

	l.bytesRead += int64(len(data))
	if l.bytesRead > MaxManifestBytes {
		return nil, clierr.Usage("the manifests exceed %d MiB", MaxManifestBytes>>20)
	}

	return data, nil
}

func (l *loader) parse(data []byte, name, dir string) error {
	if bytes.Contains(data, []byte("[[")) && secretTemplateRE.Match(data) {
		return clierr.Usage("%s holds GKO secret templating ([[ secret … ]]) (APPLY-002)", name).
			WithHint("use a secret:// reference, or valueFrom {file|env} for gctl reconcile kinds")
	}

	dec := yaml.NewDecoder(bytes.NewReader(data))

	for i := 0; ; i++ {
		var raw any

		err := dec.Decode(&raw)
		if errors.Is(err, io.EOF) {
			return nil
		}

		if err != nil {
			return clierr.Usage("%s: document %d is not valid YAML or JSON", name, i+1)
		}

		if raw == nil {
			continue
		}

		if len(l.set.Docs) >= MaxDocuments {
			return clierr.Usage("the manifests hold more than %d documents", MaxDocuments)
		}

		doc, warns, err := buildDoc(raw, fmt.Sprintf("%s#%d", name, i+1), dir)
		if err != nil {
			return err
		}

		l.set.Docs = append(l.set.Docs, doc)
		l.set.Warnings = append(l.set.Warnings, warns...)
	}
}

// normalise turns a decoded YAML value into the JSON data model
// (map[string]any, []any, float64, string, bool, nil).
func normalise(v any) (map[string]any, error) {
	data, err := json.Marshal(v)
	if err != nil {
		return nil, err
	}

	var m map[string]any
	if err := json.Unmarshal(data, &m); err != nil {
		return nil, err
	}

	return m, nil
}

func checkDuplicates(docs []*Doc) error {
	seen := map[string]string{}

	for _, d := range docs {
		key := d.ID()
		if prev, ok := seen[key]; ok {
			return clierr.Usage("%s is declared twice (%s and %s)", key, prev, d.Source)
		}

		seen[key] = d.Source
	}

	return nil
}
