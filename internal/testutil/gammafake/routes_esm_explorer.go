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
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"strings"
)

// The paged explorer lists and the consumer-group describe, as 4.14.3
// answers them (spec esm-2.0.2 and a live probe, a Kafka fixture): page
// 1-based, perPage 1..100 (list-topics 10 by default, list-consumer-groups
// 25), sorted by name / groupId; nameFilter is a case-insensitive
// "contains"; topicFilter keeps the groups with committed offsets on a
// topic whose name contains it; a group id the cluster does not have is
// described 200 state DEAD with no members and no offsets.

// ObserveConsumerGroups is the number of consumer groups of the fake cluster:
// more than one default page (25).
const ObserveConsumerGroups = 30

type observeGroup struct {
	id, topic string
}

// observeGroups: "billing" on orders, then group-01 … on events.
func observeGroups() []observeGroup {
	out := []observeGroup{{"billing", "orders"}}
	for i := 1; i < ObserveConsumerGroups; i++ {
		out = append(out, observeGroup{fmt.Sprintf("group-%02d", i), "events"})
	}

	return out
}

var observeTopics = []string{"events", "orders", ObserveSkewTopic}

// observeExplorerList answers list-topics or list-consumer-groups (true) or
// leaves the request to the static answers (false).
func observeExplorerList(op string, r *http.Request, body map[string]any) (Response, bool) {
	var defaultPerPage int

	switch op {
	case "list-topics":
		defaultPerPage = 10
	case "list-consumer-groups":
		defaultPerPage = 25
	default:
		return Response{}, false
	}

	page, perPage, bad := observeExplorerPaging(r.URL.Query(), defaultPerPage)
	if bad {
		return observeJSON(http.StatusBadRequest, map[string]any{"message": "Invalid pagination", "technicalCode": "INVALID_PARAMETERS"}), true
	}

	name, _ := body["nameFilter"].(string)
	items := []map[string]any{}

	if op == "list-topics" {
		for _, t := range observeTopics {
			if observeContains(t, name) {
				parts := observeTopicMessages(t)
				count := 0

				for _, p := range parts {
					count += len(p)
				}

				items = append(items, map[string]any{"name": t, "internal": false, "partitionCount": len(parts), "replicationFactor": 1,
					"messageCount": count, "size": 1, "underReplicatedCount": 0})
			}
		}
	} else {
		topic, _ := body["topicFilter"].(string)

		for _, g := range observeGroups() {
			if observeContains(g.id, name) && (topic == "" || strings.Contains(g.topic, topic)) {
				items = append(items, map[string]any{"groupId": g.id, "state": "EMPTY", "membersCount": 0, "numTopics": 1, "totalLag": 0,
					"coordinator": map[string]any{"id": 0, "host": "broker.example.com", "port": 9092}})
			}
		}
	}

	return observeJSON(http.StatusOK, observeExplorerPage(items, page, perPage)), true
}

func observeContains(s, part string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(part))
}

// observeExplorerPaging reads page and perPage; bad is a value out of range.
func observeExplorerPaging(q url.Values, defaultPerPage int) (page, perPage int, bad bool) {
	page, perPage = 1, defaultPerPage

	if v := q.Get("page"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 {
			return 0, 0, true
		}

		page = n
	}

	if v := q.Get("perPage"); v != "" {
		n, err := strconv.Atoi(v)
		if err != nil || n < 1 || n > 100 {
			return 0, 0, true
		}

		perPage = n
	}

	return page, perPage, false
}

func observeExplorerPage(items []map[string]any, page, perPage int) map[string]any {
	from := min((page-1)*perPage, len(items))
	to := min(from+perPage, len(items))
	data := items[from:to]

	return map[string]any{"data": data, "pagination": map[string]any{"page": page, "perPage": perPage,
		"pageCount": (len(items) + perPage - 1) / perPage, "pageItemsCount": len(data), "totalCount": len(items)}}
}

// observeDescribeGroup answers describe-consumer-group: 400 without a groupId,
// the group's offsets when it exists, DEAD and empty otherwise.
func observeDescribeGroup(body map[string]any) Response {
	id, _ := body["groupId"].(string)
	if id == "" {
		return observeJSON(http.StatusBadRequest, map[string]any{"message": "groupId is required", "technicalCode": "INVALID_PARAMETERS"})
	}

	coordinator := map[string]any{"id": 0, "host": "broker.example.com", "port": 9092}

	for _, g := range observeGroups() {
		if g.id == id {
			return observeJSON(http.StatusOK, map[string]any{"groupId": id, "state": "EMPTY", "partitionAssignor": "", "coordinator": coordinator,
				"members": []any{}, "offsets": []any{map[string]any{"topic": g.topic, "partition": 0, "committedOffset": 3, "endOffset": 3, "lag": 0}}})
		}
	}

	return observeJSON(http.StatusOK, map[string]any{"groupId": id, "state": "DEAD", "partitionAssignor": "", "coordinator": coordinator,
		"members": []any{}, "offsets": []any{}})
}
