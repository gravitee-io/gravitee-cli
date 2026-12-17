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

package gammafake

import (
	"net/http"
	"strings"
	"sync"
)

// ESM members and groups of a connection (owner: wp12-observe), with the
// 4.14.3 rules recorded live with a second user (spikes.md WP12 SB-ESM-2,
// WP12-C3-1): one PRIMARY_OWNER per connection, set only by a transfer
// (add or PUT to it: 400 explorermembers.invalid; PUT or DELETE of the
// primary owner: 409 text); a second add: 400 api.exists; a member PUT
// answers 200 with the member (also for its current role), a group PUT of
// its current role is 400 api.exists; DELETE is 204 even for an absent
// entry; an unknown role is 404 role.notFound; a user id starting with
// "unknown" is 404 user.notFound. A transfer to the current owner is a 204
// no-op; the old owner takes currentPrimaryOwnerNewRole (default USER).

// esmOwner is the placeholder primary owner of every connection.
const esmOwner = "user-1"

type esmEntry struct {
	id, name, role string
}

// esmAccess holds the members and groups of each connection; a connection
// seen for the first time has its primary owner only.
type esmAccess struct {
	members map[string][]esmEntry
	groups  map[string][]esmEntry
	mu      sync.Mutex
}

func newESMAccess() *esmAccess {
	return &esmAccess{members: map[string][]esmEntry{}, groups: map[string][]esmEntry{}}
}

func (a *esmAccess) list(conn string, groups bool) []esmEntry {
	if groups {
		return a.groups[conn]
	}

	if _, ok := a.members[conn]; !ok {
		a.members[conn] = []esmEntry{{id: esmOwner, name: "placeholder", role: "PRIMARY_OWNER"}}
	}

	return a.members[conn]
}

func (a *esmAccess) set(conn string, groups bool, list []esmEntry) {
	if groups {
		a.groups[conn] = list
	} else {
		a.members[conn] = list
	}
}

func esmEntryJSON(e esmEntry, groups bool) map[string]any {
	if groups {
		return map[string]any{"id": e.id, "name": e.name, "roleName": e.role}
	}

	return map[string]any{"id": e.id, "displayName": e.name, "roles": []any{map[string]any{"scope": "EXPLORER", "name": e.role}}}
}

func esmFind(list []esmEntry, id string) int {
	for i, e := range list {
		if e.id == id {
			return i
		}
	}

	return -1
}

func esmError(status int, code, msg string) Response {
	return wp12JSON(status, map[string]any{"message": msg, "technicalCode": code, "http_status": status})
}

func esmText(status int, msg string) Response {
	return Response{Status: status, Body: []byte(msg), Header: http.Header{"Content-Type": {"text/plain"}}}
}

// esmRole checks a role name: PRIMARY_OWNER is refused, an unknown name is
// not found.
func esmRole(role string) (Response, bool) {
	switch role {
	case "USER", "OWNER":
		return Response{}, true
	case "PRIMARY_OWNER":
		return esmError(400, "explorermembers.invalid", "An EXPLORER must always have only one PRIMARY_OWNER !"), false
	default:
		return esmError(404, "role.notFound", "Role [EXPLORER_"+role+"] cannot be found."), false
	}
}

func (a *esmAccess) routes(s *Server, esm string) {
	for _, groups := range []bool{false, true} {
		base := esm + "/connections/{id}/members"
		key := "userId"

		if groups {
			base += "/groups"
			key = "groupId"
		}

		s.Handle(http.MethodGet, base, func(r *http.Request) Response {
			a.mu.Lock()
			defer a.mu.Unlock()

			out := []any{}
			for _, e := range a.list(connOf(r), groups) {
				out = append(out, esmEntryJSON(e, groups))
			}

			return wp12JSON(200, out)
		})
		s.Handle(http.MethodPost, base, func(r *http.Request) Response { return a.add(r, groups, key) })
		s.Handle(http.MethodPut, base+"/{entry}", func(r *http.Request) Response { return a.update(r, groups) })
		s.Handle(http.MethodDelete, base+"/{entry}", func(r *http.Request) Response { return a.remove(r, groups) })
	}

	s.Handle(http.MethodPost, esm+"/connections/{id}/members/_transfer-ownership", a.transfer)
}

// connOf is the connection id of a members route: the segment after
// "connections".
func connOf(r *http.Request) string {
	segs := split(r.URL.EscapedPath())
	for i, s := range segs {
		if s == "connections" && i+1 < len(segs) {
			return segs[i+1]
		}
	}

	return ""
}

func (a *esmAccess) add(r *http.Request, groups bool, key string) Response {
	body := wp12Body(r)
	role, _ := body["roleName"].(string)

	if resp, ok := esmRole(role); !ok {
		return resp
	}

	id, _ := body[key].(string)
	if id == "" {
		id, _ = body["externalReference"].(string)
	}

	if strings.HasPrefix(id, "unknown") {
		return esmError(404, "user.notFound", "User ["+id+"] cannot be found.")
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	conn := connOf(r)
	list := a.list(conn, groups)

	if esmFind(list, id) >= 0 {
		return esmError(400, "api.exists", "already a member")
	}

	a.set(conn, groups, append(append([]esmEntry(nil), list...), esmEntry{id: id, name: "placeholder", role: role}))

	return Response{Status: http.StatusCreated}
}

func (a *esmAccess) update(r *http.Request, groups bool) Response {
	body := wp12Body(r)
	role, _ := body["roleName"].(string)
	id := wp12Seg(r, -1)

	a.mu.Lock()
	defer a.mu.Unlock()

	conn := connOf(r)
	list := a.list(conn, groups)

	i := esmFind(list, id)
	if i < 0 {
		return esmError(404, "user.notFound", "User ["+id+"] cannot be found.")
	}

	if !groups && list[i].role == "PRIMARY_OWNER" {
		return esmText(409, "The primary owner's role cannot be changed — transfer ownership first.")
	}

	if resp, ok := esmRole(role); !ok {
		return resp
	}

	if groups && list[i].role == role {
		return esmError(400, "api.exists", "the group already has this role")
	}

	list[i].role = role

	if groups {
		return Response{Status: http.StatusNoContent}
	}

	out := esmEntryJSON(list[i], false)
	out["email"] = "placeholder@example.com"

	return wp12JSON(200, out)
}

func (a *esmAccess) remove(r *http.Request, groups bool) Response {
	id := wp12Seg(r, -1)

	a.mu.Lock()
	defer a.mu.Unlock()

	conn := connOf(r)
	list := a.list(conn, groups)

	i := esmFind(list, id)
	if i < 0 {
		return Response{Status: http.StatusNoContent}
	}

	if !groups && list[i].role == "PRIMARY_OWNER" {
		return esmText(409, "The primary owner cannot be removed — transfer ownership first.")
	}

	a.set(conn, groups, append(append([]esmEntry(nil), list[:i]...), list[i+1:]...))

	return Response{Status: http.StatusNoContent}
}

func (a *esmAccess) transfer(r *http.Request) Response {
	body := wp12Body(r)
	id, _ := body["userId"].(string)

	newRole, _ := body["currentPrimaryOwnerNewRole"].(string)
	if newRole == "" {
		newRole = "USER"
	}

	if newRole == "PRIMARY_OWNER" {
		return esmError(400, "role.transferNotAllowed", "The [PRIMARY_OWNER] role cannot be transferred to a Primary Owner.")
	}

	if resp, ok := esmRole(newRole); !ok {
		return resp
	}

	if id == "" || strings.HasPrefix(id, "unknown") {
		return esmError(404, "user.notFound", "User ["+id+"] cannot be found.")
	}

	a.mu.Lock()
	defer a.mu.Unlock()

	conn := connOf(r)
	list := append([]esmEntry(nil), a.list(conn, false)...)

	for i := range list {
		if list[i].role == "PRIMARY_OWNER" {
			if list[i].id == id {
				return Response{Status: http.StatusNoContent}
			}

			list[i].role = newRole
		}
	}

	if i := esmFind(list, id); i >= 0 {
		list[i].role = "PRIMARY_OWNER"
	} else {
		list = append(list, esmEntry{id: id, name: "placeholder", role: "PRIMARY_OWNER"})
	}

	a.set(conn, false, list)

	return Response{Status: http.StatusNoContent}
}
