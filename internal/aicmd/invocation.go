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

package aicmd

import (
	"sync"

	"gravitee.io/gctl/internal/client"
)

// EnvAgent names the calling agent; it is appended to the User-Agent when it
// matches ^[A-Za-z0-9._-]{1,32}$ (SEC-12).
const EnvAgent = "GCTL_AGENT"

var (
	invocationOnce sync.Once
	invocationID   string
)

// InvocationID returns the per-process invocation id sent as
// X-Gctl-Invocation-Id and echoed in action and plan results.
func InvocationID() string {
	invocationOnce.Do(func() {
		invocationID = client.NewInvocationID()
	})

	return invocationID
}
