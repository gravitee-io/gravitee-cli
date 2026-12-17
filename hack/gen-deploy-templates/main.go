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

// Command gen-deploy-templates builds the `gctl deploy` catalogue: it
// extracts every Docker Compose and Helm values snippet of the official
// Gravitee documentation (gravitee-io/gravitee-platform-docs) at a pinned
// commit, with provenance, plus the known-keys model of the pinned official
// Helm charts. It reads local checkouts only and never opens a connection.
//
//	git clone https://github.com/gravitee-io/gravitee-platform-docs <docs>
//	git -C <docs> checkout <commit>
//	helm pull --repo https://helm.gravitee.io apim --version 4.14.11 --untar --untardir <charts>/apim-4.14.11
//	go run ./hack/gen-deploy-templates -docs <docs> -commit <commit> -commit-date <date> \
//	    -chart apim/4.14=<charts>/apim-4.14.11/apim …
//
// See hack/gen-deploy-templates/README.md for the full re-pin procedure.
package main

import (
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
)

const (
	docsRepo  = "https://github.com/gravitee-io/gravitee-platform-docs"
	docsSite  = "https://documentation.gravitee.io"
	chartRepo = "https://helm.gravitee.io"
)

// chartFlags collects repeated -chart product/version=dir flags.
type chartFlags map[string]string

func (c chartFlags) String() string { return fmt.Sprint(map[string]string(c)) }

func (c chartFlags) Set(v string) error {
	key, dir, ok := strings.Cut(v, "=")
	if !ok || !strings.Contains(key, "/") {
		return fmt.Errorf("want product/version=dir, got %q", v)
	}

	c[key] = dir

	return nil
}

type options struct {
	docs, commit, commitDate, out, report string
	versions, published                   []string
	charts                                chartFlags
}

func main() {
	os.Exit(runMain(os.Args[1:], os.Stderr))
}

// runMain parses the flags and runs the generator; it returns the exit code.
func runMain(args []string, stderr io.Writer) int {
	opts := options{charts: chartFlags{}}

	var versions, published string

	fs := flag.NewFlagSet("gen-deploy-templates", flag.ContinueOnError)
	fs.SetOutput(stderr)
	fs.StringVar(&opts.docs, "docs", "", "Local checkout of gravitee-platform-docs at the pinned commit (required)")
	fs.StringVar(&opts.commit, "commit", "", "The pinned docs commit (required)")
	fs.StringVar(&opts.commitDate, "commit-date", "", "Commit date of the pinned docs commit")
	fs.StringVar(&opts.out, "out", "internal/deploy/catalog", "Output directory")
	fs.StringVar(&opts.report, "report", "", "Write a review report of skipped and near-miss blocks to this file")
	fs.StringVar(&versions, "versions", "4.14,4.15", "Docs versions to extract")
	fs.StringVar(&published, "published", "apim/4.14,am/4.14", "product/version pairs live on the docs site")
	fs.Var(opts.charts, "chart", "product/version=dir of an untarred official chart (repeatable)")

	if err := fs.Parse(args); err != nil {
		return 2
	}

	opts.versions = strings.Split(versions, ",")
	opts.published = strings.Split(published, ",")

	if opts.docs == "" || opts.commit == "" {
		fmt.Fprintln(stderr, "-docs and -commit are required")

		return 2
	}

	if err := run(opts); err != nil {
		fmt.Fprintln(stderr, "gen-deploy-templates:", err)

		return 1
	}

	return 0
}
