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
	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/gamma"
)

// The server stores two rules or two notifications with one name, so a
// create run twice would leave a duplicate. A create first lists the
// collection and refuses a name already used (exit 6, no POST).

// refuseTakenName fails with exit 6 when a listed item has exactly name.
func refuseTakenName(p gamma.Page, kind, name, update string) error {
	id, taken := leaf.FindByName(p, name)
	if !taken {
		return nil
	}

	return clierr.Conflict("an %s named %q already exists (id %s): a second create would store a duplicate",
		kind, clierr.Sanitize(name), clierr.Sanitize(id)).
		WithHint("change it with `" + update + " " + clierr.Sanitize(id) + " -f <file>`, or choose another name")
}
