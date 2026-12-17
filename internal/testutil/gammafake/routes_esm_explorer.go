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
// answers them (spec esm-2.0.2 and spike WP12-R2S3, a Kafka fixture):
// page 1-based, perPage 1..100 (list-topics 10 by default,
// list-consumer-groups 25), sorted by name / groupId; nameFilter is a
// case-insensitive "contains"; topicFilter keeps the groups with committed
// offsets on a topic whose name contains it; a group id the cluster does
// not have is described 200 state DEAD with no members and no offsets.

// WP12ConsumerGroups is the number of consumer groups of the fake cluster:
// more than one default page (25).
const WP12ConsumerGroups = 30

type wp12Group struct {
	id, topic string
}

// wp12Groups: "billing" on orders, then group-01 … on events.
func wp12Groups() []wp12Group {
	out := []wp12Group{{"billing", "orders"}}
	for i := 1; i < WP12ConsumerGroups; i++ {
		out = append(out, wp12Group{fmt.Sprintf("group-%02d", i), "events"})
	}

	return out
}

var wp12Topics = []string{"events", "orders", WP12SkewTopic}

// wp12ExplorerList answers list-topics or list-consumer-groups (true) or
// leaves the request to the static answers (false).
func wp12ExplorerList(op string, r *http.Request, body map[string]any) (Response, bool) {
	var defaultPerPage int

	switch op {
	case "list-topics":
		defaultPerPage = 10
	case "list-consumer-groups":
		defaultPerPage = 25
	default:
		return Response{}, false
	}

	page, perPage, bad := wp12ExplorerPaging(r.URL.Query(), defaultPerPage)
	if bad {
		return wp12JSON(http.StatusBadRequest, map[string]any{"message": "Invalid pagination", "technicalCode": "INVALID_PARAMETERS"}), true
	}

	name, _ := body["nameFilter"].(string)
	items := []map[string]any{}

	if op == "list-topics" {
		for _, t := range wp12Topics {
			if wp12Contains(t, name) {
				parts := wp12TopicMessages(t)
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

		for _, g := range wp12Groups() {
			if wp12Contains(g.id, name) && (topic == "" || strings.Contains(g.topic, topic)) {
				items = append(items, map[string]any{"groupId": g.id, "state": "EMPTY", "membersCount": 0, "numTopics": 1, "totalLag": 0,
					"coordinator": map[string]any{"id": 0, "host": "broker.example.com", "port": 9092}})
			}
		}
	}

	return wp12JSON(http.StatusOK, wp12ExplorerPage(items, page, perPage)), true
}

func wp12Contains(s, part string) bool {
	return strings.Contains(strings.ToLower(s), strings.ToLower(part))
}

// wp12ExplorerPaging reads page and perPage; bad is a value out of range.
func wp12ExplorerPaging(q url.Values, defaultPerPage int) (page, perPage int, bad bool) {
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

func wp12ExplorerPage(items []map[string]any, page, perPage int) map[string]any {
	from := min((page-1)*perPage, len(items))
	to := min(from+perPage, len(items))
	data := items[from:to]

	return map[string]any{"data": data, "pagination": map[string]any{"page": page, "perPage": perPage,
		"pageCount": (len(items) + perPage - 1) / perPage, "pageItemsCount": len(data), "totalCount": len(items)}}
}

// wp12DescribeGroup answers describe-consumer-group: 400 without a groupId,
// the group's offsets when it exists, DEAD and empty otherwise.
func wp12DescribeGroup(body map[string]any) Response {
	id, _ := body["groupId"].(string)
	if id == "" {
		return wp12JSON(http.StatusBadRequest, map[string]any{"message": "groupId is required", "technicalCode": "INVALID_PARAMETERS"})
	}

	coordinator := map[string]any{"id": 0, "host": "broker.example.com", "port": 9092}

	for _, g := range wp12Groups() {
		if g.id == id {
			return wp12JSON(http.StatusOK, map[string]any{"groupId": id, "state": "EMPTY", "partitionAssignor": "", "coordinator": coordinator,
				"members": []any{}, "offsets": []any{map[string]any{"topic": g.topic, "partition": 0, "committedOffset": 3, "endOffset": 3, "lag": 0}}})
		}
	}

	return wp12JSON(http.StatusOK, map[string]any{"groupId": id, "state": "DEAD", "partitionAssignor": "", "coordinator": coordinator,
		"members": []any{}, "offsets": []any{}})
}
