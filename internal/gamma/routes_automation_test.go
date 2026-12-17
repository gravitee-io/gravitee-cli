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

package gamma

import (
	"encoding/json"

	"gravitee.io/gctl/internal/automation"
)

// Route probe of the Automation API (owner: wp6-declarative). The adapter
// lives in internal/automation; it runs here on the service's recording
// client so its routes are pinned with every other area's.
func init() {
	registerRouteProbe("automation", func(s Service) {
		svc, _ := s.(*service)
		a := automation.NewClient(svc.client, svc.resolved)

		for _, k := range automation.Kinds {
			ref := automation.Ref{Kind: k, Parent: probeID, Hrid: probeID}

			_, _ = a.Get(ref)
			_, _ = a.Put(ref, json.RawMessage(`{}`), false)
			_ = a.Delete(ref, false)

			if k.DryRunPut {
				_, _ = a.Put(ref, json.RawMessage(`{}`), true)
			}

			if k.DryRunDelete {
				_ = a.Delete(ref, true)
			}
		}
	})
}
