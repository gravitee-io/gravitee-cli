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

package mcpdiscover

import (
	"errors"
	"net"
	"net/url"
	"strings"
	"syscall"
)

// ErrLinkLocal refuses a link-local or cloud-metadata address: local
// discovery would send the user's header credential there (SSRF, SEC-P2-1
// rule 3). Loopback and private addresses stay allowed: reaching a server
// the control plane cannot reach is what local discovery is for.
var ErrLinkLocal = errors.New("the MCP server URL is a link-local or cloud-metadata address, which local discovery refuses " +
	"unless --allow-link-local is given")

// metadataHosts are cloud instance-metadata names.
var metadataHosts = map[string]bool{
	"metadata.google.internal": true, "metadata.goog": true, "metadata": true,
	"instance-data": true, "instance-data.ec2.internal": true, "metadata.azure.com": true,
}

// blockedIP reports a link-local or metadata address (169.254.0.0/16,
// fe80::/10, the AWS IPv6 metadata address fd00:ec2::254).
func blockedIP(ip net.IP) bool {
	return ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast() || ip.Equal(net.ParseIP("fd00:ec2::254"))
}

// CheckHost refuses a URL whose host is a metadata name or a link-local
// literal address, unless allow is set. Names are checked again after DNS
// resolution, when the connection is made (dialControl).
func CheckHost(raw string, allow bool) error {
	if allow {
		return nil
	}

	u, err := url.Parse(raw)
	if err != nil {
		return nil //nolint:nilerr // CheckURL reports a bad URL
	}

	h := strings.TrimSuffix(strings.ToLower(u.Hostname()), ".")
	if metadataHosts[h] {
		return ErrLinkLocal
	}

	if ip := net.ParseIP(h); ip != nil && blockedIP(ip) {
		return ErrLinkLocal
	}

	return nil
}

// dialControl refuses a connection to a blocked address after DNS
// resolution, so a name that resolves to a metadata address is refused too.
func dialControl(allow bool) func(network, address string, _ syscall.RawConn) error {
	return func(_, address string, _ syscall.RawConn) error {
		if allow {
			return nil
		}

		host, _, err := net.SplitHostPort(address)
		if err != nil {
			return err
		}

		if ip := net.ParseIP(host); ip != nil && blockedIP(ip) {
			return ErrLinkLocal
		}

		return nil
	}
}
