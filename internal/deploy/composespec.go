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

package deploy

import "strings"

// composeTopKeys are the top-level keys of the Compose specification.
var composeTopKeys = setOf("version", "name", "include", "services", "networks", "volumes", "secrets", "configs", "models")

// composeServiceKeys are the service attributes of the Compose
// specification (compose-spec schema, services.*).
var composeServiceKeys = setOf(
	"annotations", "attach", "build", "blkio_config", "cap_add", "cap_drop", "cgroup", "cgroup_parent",
	"command", "configs", "container_name", "cpu_count", "cpu_percent", "cpu_shares", "cpu_quota",
	"cpu_period", "cpu_rt_period", "cpu_rt_runtime", "cpus", "cpuset", "credential_spec", "depends_on",
	"deploy", "develop", "device_cgroup_rules", "devices", "dns", "dns_opt", "dns_search", "domainname",
	"entrypoint", "env_file", "environment", "expose", "extends", "external_links", "extra_hosts", "gpus",
	"group_add", "healthcheck", "hostname", "image", "init", "ipc", "isolation", "labels", "label_file",
	"links", "logging", "mac_address", "mem_limit", "mem_reservation", "mem_swappiness", "memswap_limit",
	"models", "network_mode", "networks", "oom_kill_disable", "oom_score_adj", "pid", "pids_limit",
	"platform", "ports", "post_start", "pre_stop", "privileged", "profiles", "provider", "pull_policy",
	"pull_refresh_after", "read_only", "restart", "runtime", "scale", "secrets", "security_opt", "shm_size",
	"stdin_open", "stop_grace_period", "stop_signal", "storage_opt", "sysctls", "tmpfs", "tty", "ulimits",
	"use_api_socket", "user", "userns_mode", "uts", "volumes", "volumes_from", "working_dir",
)

func setOf(items ...string) map[string]bool {
	m := make(map[string]bool, len(items))
	for _, i := range items {
		m[i] = true
	}

	return m
}

// IsComposeTopKey reports whether k is a valid top-level Compose key.
func IsComposeTopKey(k string) bool {
	return composeTopKeys[k] || strings.HasPrefix(k, "x-")
}

// IsComposeServiceKey reports whether k is a valid Compose service key.
func IsComposeServiceKey(k string) bool {
	return composeServiceKeys[k] || strings.HasPrefix(k, "x-")
}
