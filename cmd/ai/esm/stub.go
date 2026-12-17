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

// Package esm holds `gctl ai esm` (wp12-observe): the ESM module's Kafka
// explorer connections, their members and groups, and bounded explorer
// reads (cluster, brokers, topics, consumer groups, messages).
package esm

import (
	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/factory"
)

// NewESMCmd builds the group.
func NewESMCmd(f *factory.Factory) *cobra.Command {
	cmd := aicmd.GroupCmd("esm", "Manage ESM (Kafka) connections and browse clusters, topics and messages")
	aicmd.ROHelp(cmd, "Browse ESM (Kafka) connections, clusters and topics", "")

	conn := group("connection", "Manage ESM connections", "Browse ESM connections",
		newConnectionListCmd(f), newConnectionGetCmd(f), newConnectionSchemaCmd(f), newConnectionPermissionsCmd(f),
		newConnectionCreateCmd(f), newConnectionUpdateCmd(f), newConnectionDeleteCmd(f), newConnectionTestCmd(f))

	member := group("member", "Manage the members of an ESM connection", "Browse the members of an ESM connection",
		newMemberListCmd(f), newMemberAddCmd(f), newMemberUpdateCmd(f), newMemberRemoveCmd(f), newTransferCmd(f))

	grp := group("group", "Manage the groups of an ESM connection", "Browse the groups of an ESM connection",
		newGroupListCmd(f), newGroupAddCmd(f), newGroupUpdateCmd(f), newGroupRemoveCmd(f))

	cmd.AddCommand(conn, member, grp,
		group("cluster", "Describe Kafka clusters", "", newClusterDescribeCmd(f)),
		group("broker", "Describe Kafka brokers", "", newBrokerDescribeCmd(f)),
		group("topic", "Browse Kafka topics", "", newTopicListCmd(f), newTopicDescribeCmd(f)),
		group("consumer-group", "Browse Kafka consumer groups", "", newConsumerGroupListCmd(f), newConsumerGroupDescribeCmd(f)),
		group("message", "Browse Kafka messages", "", newMessageBrowseCmd(f)),
	)

	return cmd
}

func group(name, short, roShort string, leaves ...*cobra.Command) *cobra.Command {
	g := aicmd.GroupCmd(name, short)
	if roShort != "" {
		aicmd.ROHelp(g, roShort, "")
	}

	g.AddCommand(leaves...)

	return g
}
