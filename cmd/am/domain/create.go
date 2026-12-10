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
	"fmt"
	"sync"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/am"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/printer"
)

type createOptions struct {
	factory     *factory.Factory
	name        string
	description string
	dataPlaneID string
	enable      bool
	count       int
	parallel    int
}

func newCreateCmd(f *factory.Factory) *cobra.Command {
	opts := &createOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "create --name <name>",
		Short: "Create a security domain",
		Example: `  gctl am domain create --name "My Domain"
  gctl am domain create --name "My Domain" --description "Production domain"
  gctl am domain create --name "My Domain" --enable
  gctl am domain create --name load-test --count 1000 --parallel 8 -o id`,
		Args: cobra.NoArgs,
		RunE: func(_ *cobra.Command, _ []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if opts.count < 1 || opts.parallel < 1 {
				return fmt.Errorf("--count and --parallel must be at least 1")
			}

			if opts.count > 1 {
				return opts.runBulk()
			}

			return opts.run()
		},
	}

	cmd.Flags().StringVar(&opts.name, "name", "", "Domain name (required)")
	cmd.Flags().StringVar(&opts.description, "description", "", "Domain description")
	cmd.Flags().StringVar(&opts.dataPlaneID, "data-plane-id", "default", "Data plane ID")
	cmd.Flags().BoolVar(&opts.enable, "enable", false, "Enable the domain after it is created")
	cmd.Flags().IntVar(&opts.count, "count", 1, "Number of domains to create; names get a -1 to -N suffix")
	cmd.Flags().IntVar(&opts.parallel, "parallel", 8, "Number of domains to create at the same time with --count")
	_ = cmd.MarkFlagRequired("name")

	return cmd
}

func (o *createOptions) run() error {
	f := o.factory

	data, err := o.createOne(f.AM(), o.name)
	if err != nil {
		return err
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if f.OutputFormat != printer.FormatTable {
		return p.PrintDetail(data)
	}

	return printDomainDetail(p, data)
}

func (o *createOptions) createOne(svc am.Service, name string) (json.RawMessage, error) {
	body := map[string]any{
		"name":        name,
		"dataPlaneId": o.dataPlaneID,
	}
	if o.description != "" {
		body["description"] = o.description
	}

	raw, _ := json.Marshal(body)

	data, err := svc.CreateDomain(json.RawMessage(raw))
	if err != nil {
		return nil, err
	}

	if !o.enable {
		return data, nil
	}

	var created struct {
		ID string `json:"id"`
	}
	if err = json.Unmarshal(data, &created); err != nil {
		return nil, fmt.Errorf("failed to parse domain: %w", err)
	}

	enabled, err := svc.PatchDomain(created.ID, json.RawMessage(`{"enabled":true}`))
	if err != nil {
		return nil, fmt.Errorf("domain %s was created with id %s, but enabling it failed: %w", name, created.ID, err)
	}

	return enabled, nil
}

func (o *createOptions) runBulk() error {
	f := o.factory

	svc := f.AM()
	results := make([]json.RawMessage, o.count)
	errs := make([]error, o.count)

	var wg sync.WaitGroup
	slots := make(chan struct{}, o.parallel)
	for i := range o.count {
		wg.Add(1)
		slots <- struct{}{}
		go func(i int) {
			defer wg.Done()
			defer func() { <-slots }()

			name := fmt.Sprintf("%s-%d", o.name, i+1)
			results[i], errs[i] = o.createOne(svc, name)
			if errs[i] != nil {
				errs[i] = fmt.Errorf("%s: %w", name, errs[i])
			}
		}(i)
	}
	wg.Wait()

	var created []any
	var failed []error
	for i := range o.count {
		if errs[i] != nil {
			failed = append(failed, errs[i])
			continue
		}

		var item any
		_ = json.Unmarshal(results[i], &item)
		created = append(created, item)
	}

	p, err := cmdutil.NewPrinter(f)
	if err != nil {
		return err
	}

	if err := p.PrintList(created, domainColumns()); err != nil {
		return err
	}

	for i, err := range failed {
		if i == 5 {
			fmt.Fprintf(f.IOStreams.Err, "  ... and %d more errors\n", len(failed)-5)
			break
		}
		fmt.Fprintf(f.IOStreams.Err, "  - %v\n", err)
	}

	if len(failed) > 0 {
		return fmt.Errorf("created %d of %d domains", len(created), o.count)
	}

	return nil
}
