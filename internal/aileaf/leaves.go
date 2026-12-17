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

package aileaf

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// Help is the help text of a leaf.
type Help struct {
	Use, Short, Long, Example string
}

// ObjectFetch reads one redacted object for the positional args.
type ObjectFetch func(svc gamma.Service, args []string) ([]byte, error)

// PageFetch reads one page (or every page) for the positional args.
type PageFetch func(svc gamma.Service, args []string, opts gamma.ListOpts) (gamma.Page, error)

// ReadLeaf builds a read-tier leaf that prints one redacted server object.
func ReadLeaf(f *factory.Factory, h Help, args cobra.PositionalArgs, fetch ObjectFetch) *cobra.Command {
	cmd := &cobra.Command{
		Use: h.Use, Short: h.Short, Long: h.Long, Example: h.Example, Args: args,
		RunE: func(_ *cobra.Command, a []string) error {
			svc, err := Service(f)
			if err != nil {
				return err
			}

			data, err := fetch(svc, a)
			if err != nil {
				return err
			}

			return PrintObject(f, data)
		},
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}

// SchemaLeaf is ReadLeaf for a schema document (a plugin or connection
// configuration schema): it prints through the schema rule, in both binaries,
// instead of the generic gctl-ro second layer (FB-25).
func SchemaLeaf(f *factory.Factory, h Help, args cobra.PositionalArgs, fetch ObjectFetch) *cobra.Command {
	cmd := ReadLeaf(f, h, args, fetch)
	cmd.RunE = func(_ *cobra.Command, a []string) error {
		svc, err := Service(f)
		if err != nil {
			return err
		}

		data, err := fetch(svc, a)
		if err != nil {
			return err
		}

		return PrintSchema(f, data)
	}

	return cmd
}

// ListLeaf builds a read-tier leaf that prints the list envelope. A paged
// leaf gets --page, --per-page and --all; an unpaged one (a bare-array
// route) always returns everything.
func ListLeaf(f *factory.Factory, h Help, args cobra.PositionalArgs, paged bool, columns []aicmd.Column, fetch PageFetch) *cobra.Command {
	var opts aicmd.PageOpts

	cmd := &cobra.Command{
		Use: h.Use, Short: h.Short, Long: h.Long, Example: h.Example, Args: args,
		RunE: func(_ *cobra.Command, a []string) error {
			lo := gamma.ListOpts{All: true}

			if paged {
				if err := opts.Validate(); err != nil {
					return err
				}

				lo = gamma.ListOpts{Page: opts.Page, PerPage: opts.PerPage, All: opts.All}
			}

			svc, err := Service(f)
			if err != nil {
				return err
			}

			page, err := fetch(svc, a, lo)
			if err != nil {
				return err
			}

			return PrintPage(f, page, columns)
		},
	}

	if paged {
		aicmd.AddPageFlags(cmd, &opts)
	}

	cmdmeta.MarkRead(cmd)
	cmdmeta.Surfaces(cmd, cmdmeta.SurfaceGamma)

	return cmd
}
