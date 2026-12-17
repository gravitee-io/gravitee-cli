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

package apim

// OutageHelp is the help text of 'apim gateway' and 'apim instance' on what
// happens to the gateways when a component stops, and how to watch them
// converge again.
const OutageHelp = `
Outages and resync:
  - The management API down, its database up, gateways reading the database
    directly: the gateways keep serving and syncing; nothing can be changed,
    and gctl cannot read, until the management API is back.
  - The repository the gateways sync from unavailable (the management
    database, or a bridge server, which may be the management API itself):
    running gateways keep serving the APIs, plans and subscriptions they last
    synced. Changes made meanwhile (deploys, closed subscriptions, revoked
    keys) reach them only on the first successful sync after recovery, and
    their heartbeats are not stored meanwhile, so they read stale here
    although they still serve traffic.
  - A gateway (re)started while that repository is unavailable has nothing to
    sync from: it serves no API (calls answer 404) until its first
    successful sync, unless the installation configures a sync source that
    survives the outage (for example distributed sync, gravitee.yml).
  - A gateway that stops: the other running gateways that deploy the same APIs
    (same sharding tags) keep serving them; its rate-limit counters are lost
    unless a shared rate-limit repository is configured. On start it syncs the
    current state: check it (fresh heartbeat, --wait-gateways below) before
    sending it traffic.
  - Watch convergence: 'gctl apim instance list' (STATE and HEARTBEAT: a fresh
    heartbeat means the gateway reaches the management side again), 'gctl apim
    gateway list --api <id>' (which running gateways deploy the API), and
    'gctl apim api deploy <id> --wait-gateways' (waits until they have synced
    the latest deployment).`
