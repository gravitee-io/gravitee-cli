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

package esm

import (
	"encoding/json"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
	"gravitee.io/gctl/internal/printer"
)

// Explorer technicalCodes of 4.14.3 for a topic the cluster does not have
// (spike WP12-R2S4): browse-messages answers 502 TOPIC_NOT_FOUND,
// describe-topic 502 CONNECTION_FAILED (the same answer as a broker it
// cannot reach).
const (
	topicNotFound    = "TOPIC_NOT_FOUND"
	connectionFailed = "CONNECTION_FAILED"
	invalidParams    = "INVALID_PARAMETERS"
)

const topicListHint = "list the topics: 'gctl ai esm topic list --connection <connectionId> --name-filter <part of the name>'"

// noTopic is exit 5 for a topic the cluster does not have; it keeps the
// server's status, technicalCode and message of the answer it replaces.
func noTopic(err error, topic string) error {
	ce := clierr.Classify(err)
	nf := clierr.NotFound("the cluster has no topic %q", clierr.Sanitize(topic)).WithHint(topicListHint).WithCause(err)
	nf.HTTPStatus, nf.TechnicalCode, nf.ServerMessage = ce.HTTPStatus, ce.TechnicalCode, ce.ServerMessage

	return nf
}

// topicDescribeError turns describe-topic's 502 CONNECTION_FAILED into exit
// 5 when the topic list (read through the same connection) proves the
// cluster has no topic of that exact name. A list that fails, or that has
// the name, leaves the server's error as it is: the cluster is then really
// unreachable or failing.
func topicDescribeError(f *factory.Factory, body map[string]any, err error) error {
	if ce := clierr.Classify(err); ce.TechnicalCode != connectionFailed {
		return err
	}

	topic, _ := body["topicName"].(string)
	lookup := map[string]any{"connectionId": body["connectionId"], "nameFilter": topic}

	page, lerr := f.AI().ESMExplorePage(gamma.ESMListTopics, lookup, gamma.ListOpts{All: true})
	if lerr != nil {
		return err
	}

	for _, raw := range page.Items {
		var it struct {
			Name string `json:"name"`
		}

		if json.Unmarshal(raw, &it) == nil && it.Name == topic {
			return err
		}
	}

	return noTopic(err, topic)
}

// browseError maps the browse-messages refusals: an unknown topic is exit
// 5 (the server's 502 is not transient), a partition the topic does not
// have keeps exit 7 with a hint.
func browseError(err error, topic string, partition int) error {
	ce := clierr.Classify(err)

	switch {
	case ce.TechnicalCode == topicNotFound:
		return noTopic(err, topic)
	case ce.TechnicalCode == invalidParams && partition >= 0:
		return ce.WithHint("the topic's partitions are listed by 'gctl ai esm topic describe " + clierr.Sanitize(topic) +
			" --connection <connectionId>' (partitions[].id)")
	}

	return err
}

// browseAnswer is the part of the browse-messages answer gctl reads.
type browseAnswer struct {
	TotalFetched *int `json:"totalFetched"`
	Data         []struct {
		Offset int64 `json:"offset"`
	} `json:"data"`
}

// browseEnvelope is the house list envelope of the messages plus the
// server's totalFetched (the messages read before the key/value filters).
type browseEnvelope struct {
	aicmd.ListEnvelope
	TotalFetched *int `json:"totalFetched,omitempty"`
}

// printBrowse prints the messages as a list and warns on stderr when the
// answer is not the window the flags describe (spike WP12-R2S4): with no
// filter, fewer messages than the server read means it dropped some (with
// several partitions it keeps the first --limit it reads, in partition
// order, not the newest or oldest overall); in SPECIFIC mode, a message
// before --offset means the offset was past the end of its partition and
// the server read from the oldest message instead.
func printBrowse(f *factory.Factory, data []byte, b *browseFlags, mode string) error {
	var ans browseAnswer
	if err := json.Unmarshal(data, &ans); err != nil {
		return leaf.PrintObject(f, data)
	}

	p := aicmd.NewPrinter(f)

	if ans.TotalFetched != nil && *ans.TotalFetched > len(ans.Data) && b.keyFilter == "" && b.valueFilter == "" {
		p.Warn("the server read %d messages and returned %d (--limit): with several partitions it keeps the first it "+
			"reads, not the %s overall; use --partition for an exact window", *ans.TotalFetched, len(ans.Data), modeWord(mode))
	}

	if mode == "SPECIFIC" {
		for _, m := range ans.Data {
			if m.Offset < b.offset {
				p.Warn("offset %d is past the end of a partition: the server read that partition from its oldest message", b.offset)

				break
			}
		}
	}

	if p.Format() != printer.FormatJSON && p.Format() != printer.FormatYAML {
		return leaf.PrintItems(f, data, "data", browseColumns())
	}

	var doc struct {
		Data []json.RawMessage `json:"data"`
	}

	_ = json.Unmarshal(data, &doc)

	return p.Value(browseEnvelope{
		ListEnvelope: aicmd.NewListEnvelope(doc.Data, 1, len(doc.Data), len(doc.Data), false),
		TotalFetched: ans.TotalFetched,
	})
}

func modeWord(mode string) string {
	if mode == "OLDEST" {
		return "oldest"
	}

	if mode == "NEWEST" {
		return "newest"
	}

	return "first from --offset"
}

func browseColumns() []aicmd.Column {
	return []aicmd.Column{
		leaf.Col("partition", "partition"), leaf.Col("offset", "offset"), leaf.Col("timestamp", "timestamp"),
		leaf.Col("key", "key"), leaf.Col("value", "value"),
	}
}
