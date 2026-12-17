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
	"net/http"
	"os"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/client"
	"gravitee.io/gctl/internal/cmdutil"
	"gravitee.io/gctl/internal/factory"
)

type waitOptions struct {
	factory   *factory.Factory
	domainID  string
	condition string
	timeout   time.Duration
	interval  time.Duration
	gateway   string
	// fromEntrypoint is true when the gateway URL came from the domain's
	// entrypoint (no flag, no AM_GATEWAY).
	fromEntrypoint bool
}

func newWaitCmd(f *factory.Factory) *cobra.Command {
	opts := &waitOptions{factory: f}

	cmd := &cobra.Command{
		Use:   "wait <domainID> --for <serving|deleted>",
		Short: "Wait until the gateway serves a domain, or until a domain is deleted",
		Long: `Wait until a domain reaches a state, then exit 0. Exit 1 when the timeout ends.

  serving  the gateway returns 200 for the domain's OIDC discovery document.
           The gateway builds its routes after 'domain enable', so the first
           requests after enable can return 404. A domain in vhost mode is
           checked with its first virtual host in the Host header.
  deleted  the management API returns 404 for the domain.

The gateway URL is, in order: --gateway-url (or --gateway), the AM_GATEWAY
environment variable, then the domain's entrypoint as AM reports it. AM builds
that entrypoint from its gravitee_gateway_url setting, which defaults to
http://localhost:8092: on a stack where the AM gateway listens elsewhere, pass
--gateway-url. gctl says on stderr when it probes the entrypoint, and a timeout
names the URL it probed.`,
		Example: `  gctl am domain enable my-domain-id && gctl am domain wait my-domain-id --for serving
  gctl am domain delete my-domain-id && gctl am domain wait my-domain-id --for deleted --timeout 2m`,
		Args: cobra.ExactArgs(1),
		RunE: func(cmd *cobra.Command, args []string) error {
			if err := cmdutil.RequireContext(f); err != nil {
				return err
			}

			if err := cmdutil.ValidateEnum(opts.condition, "for", []string{"serving", "deleted"}); err != nil {
				return err
			}

			if opts.interval <= 0 {
				return fmt.Errorf("--interval must be greater than 0")
			}

			opts.domainID = args[0]

			return opts.run(cmd)
		},
	}

	cmd.Flags().StringVar(&opts.condition, "for", "serving", "State to wait for: serving, deleted")
	cmd.Flags().DurationVar(&opts.timeout, "timeout", 60*time.Second, "Maximum time to wait")
	cmd.Flags().DurationVar(&opts.interval, "interval", time.Second, "Time between checks")
	cmd.Flags().StringVar(&opts.gateway, "gateway-url", "", "AM gateway URL (default: AM_GATEWAY, or the domain entrypoint)")
	cmd.Flags().StringVar(&opts.gateway, "gateway", "", "Same as --gateway-url")

	return cmd
}

func (o *waitOptions) run(cmd *cobra.Command) error {
	check := o.deleted
	if o.condition == "serving" {
		target, err := o.discoveryTarget()
		if err != nil {
			return err
		}

		check = func() (bool, string, error) { return serving(cmd, target) }
	}

	deadline := time.Now().Add(o.timeout)
	for {
		done, last, err := check()
		if err != nil {
			return err
		}

		if done {
			p, printerErr := cmdutil.NewPrinter(o.factory)
			if printerErr != nil {
				return printerErr
			}

			p.PrintMessage("Domain '%s' is %s.", o.domainID, o.condition)

			return nil
		}

		if time.Now().Add(o.interval).After(deadline) {
			err := fmt.Errorf("domain '%s' is not %s after %s (last check: %s)", o.domainID, o.condition, o.timeout, last)
			if o.fromEntrypoint {
				err = fmt.Errorf("%w\nHint: the URL is the domain's entrypoint as AM reports it (gravitee_gateway_url, "+
					"default http://localhost:8092); if the AM gateway listens elsewhere, pass --gateway-url <url> or set AM_GATEWAY", err)
			}

			return err
		}

		select {
		case <-cmd.Context().Done():
			return cmd.Context().Err()
		case <-time.After(o.interval):
		}
	}
}

type discoveryTarget struct {
	url  string
	host string
}

func (o *waitOptions) discoveryTarget() (discoveryTarget, error) {
	data, err := o.factory.AM().GetDomain(o.domainID)
	if err != nil {
		return discoveryTarget{}, err
	}

	var domain struct {
		Path      string `json:"path"`
		HRID      string `json:"hrid"`
		VhostMode bool   `json:"vhostMode"`
		Vhosts    []struct {
			Host string `json:"host"`
			Path string `json:"path"`
		} `json:"vhosts"`
	}
	if err = json.Unmarshal(data, &domain); err != nil {
		return discoveryTarget{}, fmt.Errorf("failed to parse domain: %w", err)
	}

	gw, err := cmdutil.AMGatewayURL(o.factory, o.gateway, o.domainID)
	if err != nil {
		return discoveryTarget{}, err
	}

	if o.gateway == "" && os.Getenv("AM_GATEWAY") == "" {
		o.fromEntrypoint = true
		_, _ = fmt.Fprintf(o.factory.IOStreams.Err, "Probing %s (the domain's entrypoint; --gateway-url overrides it).\n", gw)
	}

	path := domain.Path
	if path == "" || path == "/" {
		path = "/" + domain.HRID
	}

	var host string
	if domain.VhostMode && len(domain.Vhosts) > 0 {
		host = domain.Vhosts[0].Host
		path = strings.TrimRight(domain.Vhosts[0].Path, "/")
	}

	return discoveryTarget{url: gw + path + "/oidc/.well-known/openid-configuration", host: host}, nil
}

func serving(cmd *cobra.Command, target discoveryTarget) (bool, string, error) {
	req, err := http.NewRequestWithContext(cmd.Context(), http.MethodGet, target.url, nil)
	if err != nil {
		return false, "", err
	}
	if target.host != "" {
		req.Host = target.host
	}

	resp, err := (&http.Client{Timeout: 5 * time.Second}).Do(req)
	if err != nil {
		return false, err.Error(), nil
	}
	defer resp.Body.Close()

	return resp.StatusCode == http.StatusOK, fmt.Sprintf("HTTP %d from %s", resp.StatusCode, target.url), nil
}

func (o *waitOptions) deleted() (bool, string, error) {
	_, err := o.factory.AM().GetDomain(o.domainID)
	if err == nil {
		return false, "the domain still exists", nil
	}

	var apiErr *client.APIError
	if errors.As(err, &apiErr) && apiErr.Status == http.StatusNotFound {
		return true, "", nil
	}

	return false, "", err
}
