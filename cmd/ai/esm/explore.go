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
	"fmt"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/cmd/ai/observe/leaf"
	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
	"gravitee.io/gctl/internal/gamma"
)

// unknownBroker is the technicalCode of describe-broker for a broker id the
// cluster does not have.
const unknownBroker = "INVALID_PARAMETERS"

// MaxBrowse is the most messages `message browse` returns (07 §16.1).
const MaxBrowse = 100

// Explorer reads connect to the cluster behind a connection: they are POST
// reads that persist nothing (07 P1b-7). Proved live against a disposable
// Kafka fixture the e2e run starts itself (O12.8, O12.11), and by unit and
// gammafake tests.

// exploreLeaf is one explorer read leaf and the flags it copies into the
// request body.
type exploreLeaf struct {
	cmd   *cobra.Command
	fills []func(body map[string]any) error
	// onErr, when set, may add a hint to the server's error or replace
	// it; body is the request that failed.
	onErr func(err error, body map[string]any) error
	// check, when set, may refuse a 200 answer (exit 5 for an object the
	// server describes although the cluster does not have it).
	check func(data []byte) error
	// page, when set (paged), makes the leaf a paged list.
	page *aicmd.PageOpts
}

// explore builds one explorer read leaf. args are its positional arguments,
// copied into the body under their names.
func explore(f *factory.Factory, use, short, op, itemsKey string, cols []aicmd.Column, args ...string) *exploreLeaf {
	var conn string

	el := &exploreLeaf{}
	el.cmd = &cobra.Command{
		Use:     use,
		Short:   short,
		Long:    short + " through an ESM connection (the server connects to the cluster; nothing is saved).",
		Example: "  gctl ai esm <group> " + use + " --connection <connectionId> -o json",
		Args:    aicmd.ExactArgs(args...),
		RunE: func(_ *cobra.Command, pos []string) error {
			body := map[string]any{"connectionId": conn}

			for i, name := range args {
				body[name] = pos[i]
			}

			for _, fill := range el.fills {
				if err := fill(body); err != nil {
					return err
				}
			}

			if el.page != nil {
				return el.printPage(f, op, body, cols)
			}

			data, err := f.AI().ESMExplore(op, body)
			if err != nil {
				if el.onErr != nil {
					return el.onErr(err, body)
				}

				return err
			}

			if el.check != nil {
				if err = el.check(data); err != nil {
					return err
				}
			}

			return leaf.PrintItems(f, data, itemsKey, cols)
		},
	}

	if len(args) == 0 {
		el.cmd.Args = aicmd.NoArgs
	}

	el.cmd.Flags().StringVar(&conn, "connection", "", "The ESM connection id (required)")
	_ = el.cmd.MarkFlagRequired("connection")
	readLeaf(el.cmd)
	// The explorer reads are POSTs off the gctl-ro allow-list, so gctl-ro
	// would always refuse them (WP8R1-F4).
	cmdmeta.ExcludeFromRO(el.cmd)
	el.cmd.Long += " Not in gctl-ro: it reads with a POST that the read-only guard does not admit."

	return el
}

// paged gives a list leaf --page, --per-page and --all: the server pages
// the explorer lists (list-topics 10 per page by default,
// list-consumer-groups 25), so without them only the first page could be
// read.
func (el *exploreLeaf) paged() *exploreLeaf {
	el.page = &aicmd.PageOpts{}
	aicmd.AddPageFlags(el.cmd, el.page)
	el.cmd.Long += fmt.Sprintf(" The server pages the list: --page and --per-page (at most %d) choose a page, --all reads every page.",
		gamma.ESMMaxPerPage)

	return el
}

func (el *exploreLeaf) printPage(f *factory.Factory, op string, body map[string]any, cols []aicmd.Column) error {
	if err := el.page.Validate(); err != nil {
		return err
	}

	if el.page.PerPage > gamma.ESMMaxPerPage {
		return clierr.Usage("--per-page must be between 1 and %d for the Kafka explorer, got %d", gamma.ESMMaxPerPage, el.page.PerPage)
	}

	p, err := f.AI().ESMExplorePage(op, body, leaf.PageFlags(*el.page))
	if err != nil {
		return err
	}

	return leaf.PrintPage(f, p, cols)
}

// str adds a string flag copied into the body when set.
func (el *exploreLeaf) str(flag, key, usage string) *exploreLeaf {
	v := new(string)
	el.cmd.Flags().StringVar(v, flag, "", usage)
	el.fills = append(el.fills, func(body map[string]any) error {
		if *v != "" {
			body[key] = *v
		}

		return nil
	})

	return el
}

func newClusterDescribeCmd(f *factory.Factory) *cobra.Command {
	el := explore(f, "describe", "Describe a Kafka cluster", gamma.ESMDescribeCluster, "", nil)
	el.cmd.Example = "  gctl ai esm cluster describe --connection <connectionId> -o json"

	return el.cmd
}

func newTopicListCmd(f *factory.Factory) *cobra.Command {
	el := explore(f, "list", "List Kafka topics", gamma.ESMListTopics, "data",
		[]aicmd.Column{leaf.Col("name", "name"), leaf.Col("partitions", "partitionCount"), leaf.Col("internal", "internal")}).
		str("name-filter", "nameFilter", "Only topics whose name contains this text").paged()
	el.cmd.Example = "  gctl ai esm topic list --connection <connectionId> --name-filter orders"

	return el.cmd
}

func newTopicDescribeCmd(f *factory.Factory) *cobra.Command {
	el := explore(f, "describe <topicName>", "Describe a Kafka topic", gamma.ESMDescribeTopic, "", nil, "topicName")
	el.cmd.Long += " Topic names are case-sensitive. A topic the cluster does not have is exit 5: the server " +
		"answers it 502 CONNECTION_FAILED, so gctl looks the name up in the topic list before it reports that."
	el.cmd.Example = "  gctl ai esm topic describe orders --connection <connectionId> -o json"
	el.onErr = func(err error, body map[string]any) error { return topicDescribeError(f, body, err) }

	return el.cmd
}

func newConsumerGroupListCmd(f *factory.Factory) *cobra.Command {
	el := explore(f, "list", "List Kafka consumer groups", gamma.ESMListConsumerGroups, "data",
		[]aicmd.Column{leaf.Col("group id", "groupId"), leaf.Col("state", "state"), leaf.Col("members", "membersCount"), leaf.Col("lag", "totalLag")}).
		str("name-filter", "nameFilter", "Only groups whose id contains this text (case ignored)").
		str("topic", "topicFilter", "Only groups with committed offsets on a topic whose name contains this text").paged()
	el.cmd.Example = "  gctl ai esm consumer-group list --connection <connectionId> --topic orders"

	return el.cmd
}

func newConsumerGroupDescribeCmd(f *factory.Factory) *cobra.Command {
	el := explore(f, "describe <groupId>", "Describe a Kafka consumer group", gamma.ESMDescribeConsumerGroup, "", nil, "groupId")
	el.cmd.Long += " A group id the cluster does not know is exit 5: the server describes it as state DEAD with no " +
		"members and no offsets (Kafka's answer for an unknown group), which is not a group to read."
	el.cmd.Example = "  gctl ai esm consumer-group describe billing --connection <connectionId> -o json"
	el.check = unknownConsumerGroup

	return el.cmd
}

// unknownConsumerGroup refuses the answer 4.14.3 gives for a group id the
// cluster does not know: 200, state DEAD, no members, no offsets (spike
// WP12-R2S3; Kafka describes any id). A DEAD group that still holds
// members or committed offsets is printed as it is.
func unknownConsumerGroup(data []byte) error {
	doc, err := leaf.Decode(data)
	if err != nil {
		return nil //nolint:nilerr // PrintItems reports the parse error.
	}

	m, _ := doc.(map[string]any)
	members, _ := m["members"].([]any)
	offsets, _ := m["offsets"].([]any)

	if m["state"] != "DEAD" || len(members) > 0 || len(offsets) > 0 {
		return nil
	}

	id, _ := m["groupId"].(string)

	return clierr.NotFound("the cluster has no consumer group %q (state DEAD, no members, no offsets)", clierr.Sanitize(id)).
		WithHint("list the groups: 'gctl ai esm consumer-group list --connection <connectionId>'")
}

func newBrokerDescribeCmd(f *factory.Factory) *cobra.Command {
	var broker int

	el := explore(f, "describe", "Describe a Kafka broker", gamma.ESMDescribeBroker, "", nil)
	el.cmd.Example = "  gctl ai esm broker describe --connection <connectionId> --broker 1 -o json"
	el.cmd.Flags().IntVar(&broker, "broker", -1, "The broker id (required)")
	_ = el.cmd.MarkFlagRequired("broker")
	el.fills = append(el.fills, func(body map[string]any) error {
		if broker < 0 {
			return clierr.Usage("--broker must be 0 or more")
		}

		body["brokerId"] = broker

		return nil
	})
	// 4.14.3 answers an id the cluster does not have with 400
	// INVALID_PARAMETERS (spike WP12-R2S2), not 404.
	el.onErr = func(err error, _ map[string]any) error {
		if ce := clierr.Classify(err); ce.TechnicalCode == unknownBroker {
			return ce.WithHint("the cluster's broker ids are its nodes[].id: 'gctl ai esm cluster describe --connection <connectionId>'")
		}

		return err
	}

	return el.cmd
}
