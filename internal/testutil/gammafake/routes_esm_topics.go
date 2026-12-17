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
	"slices"
	"strconv"
)

// The fake's Kafka topics behind every connection, with the answers of the
// 4.14.3 explorer for describe-topic and browse-messages (spike
// WP12-R2S4, a Kafka fixture):
//   - describe-topic of a topic the cluster does not have: 502
//     CONNECTION_FAILED "Failed to connect to Kafka cluster" (not 404);
//     without topicName 400 INVALID_PARAMETERS.
//   - browse-messages: limit 1..1000 (else 400); an unknown topic 502
//     TOPIC_NOT_FOUND; a partition the topic does not have 400
//     INVALID_PARAMETERS; SPECIFIC/TIMESTAMP need offsetValue (400).
//     Every partition (or the one asked) is read from its start offset
//     (NEWEST: end - limit, OLDEST: 0, SPECIFIC: offsetValue or 0 when it
//     is past the end, TIMESTAMP: the first message at or after it), at
//     most limit messages each; totalFetched counts them all; the key and
//     value filters (case-insensitive contains) apply next; the answer
//     keeps the first limit messages in the order the partitions were
//     read, which is not time order (the fake reads the last partition
//     first, as the live skewed topic showed).

// WP12SkewTopic has six messages in partition 0 and one in partition 1.
const WP12SkewTopic = "skewed"

type wp12Message struct {
	key, value string
	partition  int
	offset     int64
	timestamp  int64
}

// wp12TopicMessages returns a topic's partitions (nil: no such topic).
func wp12TopicMessages(topic string) [][]wp12Message {
	mk := func(p int, keys ...string) []wp12Message {
		out := make([]wp12Message, 0, len(keys))
		for i, k := range keys {
			out = append(out, wp12Message{key: k, value: fmt.Sprintf(`{"key":%q,"note":"Synthetic"}`, k), partition: p,
				offset: int64(i), timestamp: int64(1000*(p+1) + i)})
		}

		return out
	}

	switch topic {
	case "orders":
		return [][]wp12Message{mk(0, "k3"), mk(1, "k1", "k2")}
	case "events":
		return [][]wp12Message{mk(0, "e0", "e1", "e2", "e3", "e4", "e5", "e6", "e7", "e8", "e9")}
	case WP12SkewTopic:
		return [][]wp12Message{mk(0, "a0", "a1", "a2", "a3", "a4", "a5"), mk(1, "b0")}
	}

	return nil
}

func wp12Invalid(msg string) Response {
	return wp12JSON(http.StatusBadRequest, map[string]any{"message": msg, "technicalCode": "INVALID_PARAMETERS"})
}

// wp12DescribeTopic answers describe-topic.
func wp12DescribeTopic(body map[string]any) Response {
	name, _ := body["topicName"].(string)
	if name == "" {
		return wp12Invalid("topicName is required")
	}

	parts := wp12TopicMessages(name)
	if parts == nil {
		return wp12JSON(http.StatusBadGateway, map[string]any{"message": "Failed to connect to Kafka cluster", "technicalCode": "CONNECTION_FAILED"})
	}

	node := map[string]any{"id": 0, "host": "broker.example.com", "port": 9092}
	partitions := make([]any, 0, len(parts))

	for i := range parts {
		partitions = append(partitions, map[string]any{"id": i, "leader": node, "replicas": []any{node}, "isr": []any{node}, "offline": []any{}})
	}

	return wp12JSON(http.StatusOK, map[string]any{"name": name, "internal": false, "partitions": partitions,
		"configs": []any{map[string]any{"name": "cleanup.policy", "value": "delete"}}})
}

// wp12BrowseMessages answers browse-messages.
func wp12BrowseMessages(r *http.Request, body map[string]any) Response {
	limit, err := strconv.Atoi(r.URL.Query().Get("limit"))
	if err != nil || limit < 1 || limit > 1000 {
		return wp12Invalid("limit must be between 1 and 1000")
	}

	name, _ := body["topicName"].(string)
	if name == "" {
		return wp12Invalid("topicName is required")
	}

	mode, _ := body["offsetMode"].(string)
	if mode == "" {
		mode = "NEWEST"
	}

	value, hasValue := body["offsetValue"]

	switch {
	case !slices.Contains([]string{"NEWEST", "OLDEST", "SPECIFIC", "TIMESTAMP"}, mode):
		return wp12Invalid("Invalid offsetMode")
	case (mode == "SPECIFIC" || mode == "TIMESTAMP") && !hasValue:
		return wp12Invalid("offsetValue is required when offsetMode is " + mode)
	}

	parts := wp12TopicMessages(name)
	if parts == nil {
		return wp12JSON(http.StatusBadGateway, map[string]any{"message": fmt.Sprintf("Topic '%s' not found", name), "technicalCode": "TOPIC_NOT_FOUND"})
	}

	if p, ok := body["partition"]; ok {
		n := intOf(p)
		if n < 0 || n >= len(parts) {
			return wp12Invalid(fmt.Sprintf("Partition %d does not exist for topic '%s'", n, name))
		}

		parts = parts[n : n+1]
	}

	fetched := []wp12Message{}

	for i := len(parts) - 1; i >= 0; i-- {
		fetched = append(fetched, wp12Window(parts[i], mode, int64(intOf(value)), limit)...)
	}

	key, _ := body["keyFilter"].(string)
	val, _ := body["valueFilter"].(string)
	data := []any{}

	for _, m := range fetched {
		if len(data) < limit && wp12Contains(m.key, key) && wp12Contains(m.value, val) {
			data = append(data, map[string]any{"partition": m.partition, "offset": m.offset, "timestamp": m.timestamp,
				"key": m.key, "value": m.value, "headers": []any{}})
		}
	}

	return wp12JSON(http.StatusOK, map[string]any{"data": data, "totalFetched": len(fetched)})
}

// wp12Window is what the server reads of one partition.
func wp12Window(msgs []wp12Message, mode string, value int64, limit int) []wp12Message {
	end := int64(len(msgs))
	start := int64(0)

	switch mode {
	case "NEWEST":
		start = max(end-int64(limit), 0)
	case "SPECIFIC":
		if value < end {
			start = max(value, 0)
		}
	case "TIMESTAMP":
		start = end

		for i, m := range msgs {
			if m.timestamp >= value {
				start = int64(i)

				break
			}
		}
	}

	return msgs[start:min(start+int64(limit), end)]
}

// wp12TopicOp answers describe-topic and browse-messages (true) or leaves
// the request to the static answers (false).
func wp12TopicOp(op string, r *http.Request, body map[string]any) (Response, bool) {
	switch op {
	case "describe-topic":
		return wp12DescribeTopic(body), true
	case "browse-messages":
		return wp12BrowseMessages(r, body), true
	}

	return Response{}, false
}
