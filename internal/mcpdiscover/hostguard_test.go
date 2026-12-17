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
	"context"
	"errors"
	"testing"
)

// WP9-R1-09: link-local and metadata hosts are refused unless allowed;
// loopback and private hosts are what local discovery is for.
func TestCheckHost(t *testing.T) {
	for raw, refused := range map[string]bool{
		"https://169.254.169.254/latest/meta-data": true, "https://[fe80::1]/mcp": true, "https://[fd00:ec2::254]/": true,
		"https://metadata.google.internal/mcp": true, "https://METADATA.GOOGLE.INTERNAL./x": true,
		"http://localhost:9000/mcp": false, "https://10.0.0.5/mcp": false, "https://mcp.example.com/mcp": false,
	} {
		err := CheckHost(raw, false)
		if (err != nil) != refused {
			t.Errorf("%s: err %v, refused want %v", raw, err, refused)
		}

		if CheckHost(raw, true) != nil {
			t.Errorf("%s: refused with allow", raw)
		}
	}
}

// The dial-time check refuses a resolved link-local address, so a name that
// resolves to the metadata service is refused too.
func TestDialControlRefusesResolvedLinkLocal(t *testing.T) {
	for addr, refused := range map[string]bool{"169.254.169.254:80": true, "[fe80::1]:443": true, "127.0.0.1:9000": false, "10.1.2.3:443": false} {
		if err := dialControl(false)("tcp", addr, nil); (err != nil) != refused {
			t.Errorf("%s: err %v, refused want %v", addr, err, refused)
		}
	}

	if dialControl(true)("tcp", "169.254.169.254:80", nil) != nil {
		t.Error("allowed dial refused")
	}
}

func TestDiscoverRefusesMetadataBeforeAnyConnection(t *testing.T) {
	_, err := Discover(context.Background(), Options{URL: "https://169.254.169.254/mcp", HeaderName: "Authorization", HeaderValue: "x"})
	if !errors.Is(err, ErrLinkLocal) {
		t.Fatalf("err = %v, want ErrLinkLocal", err)
	}
}
