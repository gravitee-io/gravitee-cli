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
	"encoding/json"
	"fmt"
	"strings"

	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// maxNamedRules is how many selecting rules a delete plan names.
const maxNamedRules = 10

// selectingRuleNotes reads the approval rules and returns the plan notes of
// a notification delete: the rules that send to it (mode INHERIT, its id in
// destinationIds). The server leaves them as they are and they send nothing
// more to it (deleteApprovalNotification); a rule whose only destination it
// was then notifies nobody. A rule the caller does not manage is listed
// without destinations, so it cannot be checked: the notes say how many.
// The notes are part of the plan, so a token planned before a rule started
// using the notification no longer confirms the delete.
func selectingRuleNotes(f *factory.Factory, id string) []string {
	page, err := f.AI().ListApprovalRules("", gamma.ListOpts{All: true})
	if err != nil {
		return []string{"the approval rules could not be read, so the rules that send to this notification were not checked"}
	}

	var (
		named     []string
		unmanaged int
	)

	for _, raw := range page.Items {
		var r struct {
			ID            string `json:"id"`
			Name          string `json:"name"`
			CanManage     *bool  `json:"canManage"`
			Notifications struct {
				Mode           string   `json:"mode"`
				DestinationIDs []string `json:"destinationIds"`
			} `json:"notifications"`
		}

		if json.Unmarshal(raw, &r) != nil {
			continue
		}

		if r.CanManage != nil && !*r.CanManage {
			unmanaged++

			continue
		}

		if r.Notifications.Mode == "INHERIT" && contains(r.Notifications.DestinationIDs, id) {
			named = append(named, fmt.Sprintf("%s (%s)", clierr.Sanitize(r.Name), clierr.Sanitize(r.ID)))
		}
	}

	var notes []string

	if len(named) > 0 {
		list := named
		if len(list) > maxNamedRules {
			list = append(append([]string{}, list[:maxNamedRules]...), fmt.Sprintf("and %d more", len(named)-maxNamedRules))
		}

		notes = append(notes, fmt.Sprintf("%d approval rule(s) send to this notification: %s; they are left as they are "+
			"and send nothing more to it (a rule with no other destination notifies nobody)", len(named), strings.Join(list, ", ")))
	}

	if unmanaged > 0 {
		notes = append(notes, fmt.Sprintf("%d approval rule(s) you do not manage were not checked (their destinations are not shown to you)", unmanaged))
	}

	return notes
}
