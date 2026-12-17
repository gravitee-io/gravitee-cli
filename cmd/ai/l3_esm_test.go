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

package ai

// L3 canary cases of `ai esm`.
func init() {
	esm := func(s string) string { return gammaRE("modules/esm/kafka-explorer/" + s) }
	conn := []string{"--connection", "c1"}

	cases := map[string]l3Case{
		"ai esm connection list":        {routes: map[string]string{esm("connections"): observeList()}},
		"ai esm connection get":         {routes: map[string]string{esm("connections/[^/?]+"): observeObj}, args: []string{"c1"}},
		"ai esm connection schema":      {routes: map[string]string{esm("connections/schema"): observeObj}},
		"ai esm connection permissions": {routes: map[string]string{esm("connections/[^/?]+/permissions"): observeObj}, args: []string{"c1"}},
		"ai esm member list":            {routes: map[string]string{esm("connections/[^/?]+/members"): observeArray()}, args: []string{"c1"}},
		"ai esm group list":             {routes: map[string]string{esm("connections/[^/?]+/members/groups"): observeArray()}, args: []string{"c1"}},
		"ai esm cluster describe":       {routes: map[string]string{esm("describe-cluster"): observeObj}, args: conn},
		"ai esm broker describe":        {routes: map[string]string{esm("describe-broker"): observeObj}, args: append([]string{"--broker", "1"}, conn...)},
		"ai esm topic list":             {routes: map[string]string{esm("list-topics"): observeList()}, args: conn},
		"ai esm topic describe":         {routes: map[string]string{esm("describe-topic"): observeObj}, args: append([]string{"orders"}, conn...)},
		"ai esm consumer-group list":    {routes: map[string]string{esm("list-consumer-groups"): observeList()}, args: conn},
		"ai esm consumer-group describe": {routes: map[string]string{esm("describe-consumer-group"): observeObj},
			args: append([]string{"billing"}, conn...)},
		"ai esm message browse": {routes: map[string]string{esm("browse-messages"): observeList()}, args: append([]string{"orders"}, conn...)},
	}

	for path, c := range cases {
		l3Cases[path] = c
	}
}
