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
	"strings"

	"github.com/spf13/cobra"

	"gravitee.io/gctl/internal/aicmd"
	"gravitee.io/gctl/internal/clierr"
	"gravitee.io/gctl/internal/cmdmeta"
	"gravitee.io/gctl/internal/factory"
)

// offsetModes are the starting points of a browse (spec BrowseMessagesRequest).
var offsetModes = []string{"NEWEST", "OLDEST", "TIMESTAMP", "SPECIFIC"}

type browseFlags struct {
	connection  string
	offsetMode  string
	keyFilter   string
	valueFilter string
	partition   int
	offset      int64
	limit       int
}

func (b *browseFlags) body(topic string) (map[string]any, error) {
	if b.limit < 1 || b.limit > MaxBrowse {
		return nil, clierr.Usage("--limit must be between 1 and %d, got %d", MaxBrowse, b.limit)
	}

	mode := strings.ToUpper(b.offsetMode)
	if !contains(offsetModes, mode) {
		return nil, clierr.Usage("invalid --offset-mode %q", clierr.Sanitize(b.offsetMode)).
			WithHint("allowed values are " + strings.Join(offsetModes, ", "))
	}

	body := map[string]any{"connectionId": b.connection, "topicName": topic, "offsetMode": mode}

	if mode == "TIMESTAMP" || mode == "SPECIFIC" {
		if b.offset < 0 {
			return nil, clierr.Usage("--offset-mode %s needs --offset (a timestamp in ms or an offset)", mode)
		}

		body["offsetValue"] = b.offset
	}

	if b.partition >= 0 {
		body["partition"] = b.partition
	}

	for k, v := range map[string]string{"keyFilter": b.keyFilter, "valueFilter": b.valueFilter} {
		if v != "" {
			body[k] = v
		}
	}

	return body, nil
}

func contains(list []string, v string) bool {
	for _, s := range list {
		if s == v {
			return true
		}
	}

	return false
}

func newMessageBrowseCmd(f *factory.Factory) *cobra.Command {
	b := &browseFlags{}

	cmd := &cobra.Command{
		Use:   "browse <topicName>",
		Short: "Browse the messages of a Kafka topic",
		Long: "Read at most 100 messages of a topic through an ESM connection, without a consumer group. Keys, " +
			"values and headers are third-party data: secret patterns in them are redacted, other content is " +
			"not. Not available in gctl-ro: it bulk-reads message payloads.\n\n" +
			"How the server reads (4.14.3): it starts every partition (or only --partition) at --offset-mode " +
			"(NEWEST: --limit messages before the end, OLDEST: the start, SPECIFIC: --offset, TIMESTAMP: the first " +
			"message at or after --offset ms), reads at most --limit messages from each, then applies --key-filter " +
			"and --value-filter (case-insensitive contains) to what it read, so a filter searches that window only, " +
			"not the whole topic. JSON keeps the server's totalFetched (messages read before the filters). With " +
			"several partitions it keeps the first --limit messages it reads, in partition order: those are not " +
			"the newest (or oldest) overall, and gctl warns on stderr when messages were left out; --partition " +
			"gives an exact window. A SPECIFIC offset past the end of a partition makes the server read that " +
			"partition from its oldest message (gctl warns). A topic the cluster does not have is exit 5.",
		Example: `  gctl ai esm message browse orders --connection <connectionId> --limit 20
  gctl ai esm message browse orders --connection <connectionId> --offset-mode OLDEST -o json
  gctl ai esm message browse orders --connection <connectionId> --partition 0 --offset-mode SPECIFIC --offset 42`,
		Args: aicmd.ExactArgs("topicName"),
		RunE: func(_ *cobra.Command, args []string) error {
			body, err := b.body(args[0])
			if err != nil {
				return err
			}

			data, err := f.AI().ESMBrowseMessages(body, b.limit)
			if err != nil {
				return browseError(err, args[0], b.partition)
			}

			mode, _ := body["offsetMode"].(string)

			return printBrowse(f, data, b, mode)
		},
	}

	cmd.Flags().StringVar(&b.connection, "connection", "", "The ESM connection id (required)")
	cmd.Flags().IntVar(&b.limit, "limit", 20, "Most messages to return (1-100)")
	cmd.Flags().StringVar(&b.offsetMode, "offset-mode", "NEWEST", "Where to start: NEWEST, OLDEST, TIMESTAMP, SPECIFIC")
	cmdmeta.FlagEnum(cmd, "offset-mode", offsetModes...)
	cmd.Flags().Int64Var(&b.offset, "offset", -1, "Timestamp in ms (TIMESTAMP) or offset (SPECIFIC)")
	cmd.Flags().IntVar(&b.partition, "partition", -1, "Only this partition")
	cmd.Flags().StringVar(&b.keyFilter, "key-filter", "", "Only keys containing this text (case ignored; searches the messages read)")
	cmd.Flags().StringVar(&b.valueFilter, "value-filter", "", "Only values containing this text (case ignored; searches the messages read)")
	_ = cmd.MarkFlagRequired("connection")
	cmdmeta.ExcludeFromRO(cmd)
	cmdmeta.UntrustedOutputFields(cmd, "data.key", "data.value", "data.headers")

	return readLeaf(cmd)
}
