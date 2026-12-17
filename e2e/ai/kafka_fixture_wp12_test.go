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

//go:build e2e_gamma

package aie2e

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// The ESM explorer tests (O12.8, O12.11) need a Kafka-compatible broker the
// stack's ESM backend can reach. When the operator gives none
// (E2E_KAFKA_BOOTSTRAP / E2E_KAFKA_SASL_*), a write run starts its own:
// one disposable Redpanda container per test, named
// dr-e2e-<runid8>-kafka-<test>, its two listeners (PLAINTEXT, and SASL
// SCRAM-SHA-256 with a throwaway password that is never printed) bound to
// 127.0.0.1 on free ports and advertised as host.docker.internal, seeded
// with one topic of three synthetic messages and one consumer group, and a
// second topic whose two partitions hold six and one messages. The
// test removes it when it ends. Only this container is created or removed:
// no other container is touched. No Docker is a FAIL, not a SKIP (05 G9
// allows no "pending KAFKA" reason).

// kafkaFixtureImage is the broker image of the fixture.
const kafkaFixtureImage = "redpandadata/redpanda:v24.3.1"

// kafkaFixtureUser is the SASL user the fixture creates.
const kafkaFixtureUser = "dr-e2e-sasl"

// kafkaFixtureTopic and kafkaFixtureGroup are the seeded topic and group;
// kafkaFixtureSkew has six messages in partition 0 and one in partition 1
// (message browse windows, spike WP12-R2S4).
const (
	kafkaFixtureTopic = "gctl-e2e-orders"
	kafkaFixtureGroup = "gctl-e2e-group"
	kafkaFixtureSkew  = "gctl-e2e-skew"
)

// wp12KafkaFixture makes sure the test has a broker: the operator's (all
// E2E_KAFKA_* set) or a container of its own, whose listeners it exports
// for the rest of the test (t.Setenv, so the e2e fence sees them too).
func wp12KafkaFixture(t *testing.T, name string) {
	t.Helper()

	if kafkaBootstrap() != "" && kafkaSASLBootstrap() != "" && getenv("E2E_KAFKA_SASL_USER") != "" && getenv("E2E_KAFKA_SASL_PASSWORD_FILE") != "" {
		t.Log("Kafka fixture: the operator's (E2E_KAFKA_*)")

		return
	}

	if _, err := exec.LookPath("docker"); err != nil {
		t.Fatal("no Kafka fixture: set E2E_KAFKA_BOOTSTRAP and E2E_KAFKA_SASL_* to a disposable broker, or install Docker so the run starts its own")
	}

	plain, sasl := freePort(t), freePort(t)
	container := runPrefix() + "kafka-" + name
	secret := randomHex(t)

	// A container of this name can only be this run's (the run id is in it).
	_ = docker(t, 30*time.Second, "rm", "-f", container)

	t.Cleanup(func() {
		if out := docker(t, 60*time.Second, "rm", "-f", container); out != nil {
			t.Errorf("Kafka fixture %s not removed: %v", container, out)
		}
	})

	config := fmt.Sprintf(`rpk redpanda config set redpanda.kafka_api "[{name: PLAIN, address: 0.0.0.0, port: %[1]d}, {name: SASL, address: 0.0.0.0, port: %[2]d, authentication_method: sasl}]" &&
rpk redpanda config set redpanda.advertised_kafka_api "[{name: PLAIN, address: host.docker.internal, port: %[1]d}, {name: SASL, address: host.docker.internal, port: %[2]d}]" &&
exec rpk redpanda start --mode dev-container --smp 1 --memory 512M --overprovisioned`, plain, sasl)

	if err := docker(t, 3*time.Minute, "run", "-d", "--name", container, "--label", "purpose=gctl-ai-e2e-fixture",
		"--add-host", "host.docker.internal:host-gateway",
		"-p", fmt.Sprintf("127.0.0.1:%d:%d", plain, plain), "-p", fmt.Sprintf("127.0.0.1:%d:%d", sasl, sasl),
		"--entrypoint", "/bin/bash", kafkaFixtureImage, "-c", config); err != nil {
		t.Fatalf("Kafka fixture: docker run: %v", err)
	}

	eventually(t, 90*time.Second, 2*time.Second, func() (bool, string) {
		out, err := dockerOutput(30*time.Second, "exec", container, "rpk", "cluster", "health")
		return err == nil && strings.Contains(out, "Healthy:") && strings.Contains(out, "true"), "broker not healthy yet"
	})

	seed := fmt.Sprintf(`set -e
rpk security user create %[1]s -p "$DR_E2E_SECRET" --mechanism SCRAM-SHA-256 >/dev/null
rpk topic create %[2]s -p 2 >/dev/null
for n in 1 2 3; do echo "{\"order\":$n,\"note\":\"synthetic\"}" | rpk topic produce %[2]s -k "k$n" >/dev/null; done
rpk topic consume %[2]s -g %[3]s -n 3 >/dev/null
rpk topic create %[4]s -p 2 >/dev/null
for n in 0 1 2 3 4 5; do echo "s$n" | rpk topic produce %[4]s -p 0 -k "a$n" >/dev/null; done
echo "s9" | rpk topic produce %[4]s -p 1 -k b0 >/dev/null`, kafkaFixtureUser, kafkaFixtureTopic, kafkaFixtureGroup, kafkaFixtureSkew)

	// The secret reaches the container through the environment of one
	// exec only: docker copies it from its own environment (-e NAME), so it
	// is never a command-line argument and never printed.
	if err := dockerEnv(t, []string{"DR_E2E_SECRET=" + secret}, 2*time.Minute, "exec", "-e", "DR_E2E_SECRET", container, "/bin/bash", "-c", seed); err != nil {
		t.Fatalf("Kafka fixture: seeding failed: %v", err)
	}

	file := filepath.Join(t.TempDir(), "sasl-password")
	if err := os.WriteFile(file, []byte(secret+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	t.Setenv("E2E_KAFKA_BOOTSTRAP", "host.docker.internal:"+strconv.Itoa(plain))
	t.Setenv("E2E_KAFKA_SASL_BOOTSTRAP", "host.docker.internal:"+strconv.Itoa(sasl))
	t.Setenv("E2E_KAFKA_SASL_USER", kafkaFixtureUser)
	t.Setenv("E2E_KAFKA_SASL_PASSWORD_FILE", file)
	t.Logf("Kafka fixture: container %s, listeners %d (PLAINTEXT) and %d (SASL)", container, plain, sasl)
}

// freePort returns a free TCP port of 127.0.0.1.
func freePort(t *testing.T) int {
	t.Helper()

	var lc net.ListenConfig

	l, err := lc.Listen(context.Background(), "tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}

	defer func() { _ = l.Close() }()

	addr, _ := l.Addr().(*net.TCPAddr)

	return addr.Port
}

func randomHex(t *testing.T) string {
	t.Helper()

	b := make([]byte, 16)
	if _, err := rand.Read(b); err != nil {
		t.Fatal(err)
	}

	return hex.EncodeToString(b)
}

// docker runs one docker command and returns an error carrying the first
// line of its output when it fails (the output never holds the secret: it
// is only in an exec's environment).
func docker(t *testing.T, timeout time.Duration, args ...string) error {
	t.Helper()

	return dockerEnv(t, nil, timeout, args...)
}

// dockerEnv is docker with extra environment entries for the docker CLI.
func dockerEnv(t *testing.T, env []string, timeout time.Duration, args ...string) error {
	t.Helper()

	out, err := dockerOutputEnv(env, timeout, args...)
	if err != nil {
		return fmt.Errorf("docker %s: %w (%s)", args[0], err, firstLine(out))
	}

	return nil
}

func dockerOutput(timeout time.Duration, args ...string) (string, error) {
	return dockerOutputEnv(nil, timeout, args...)
}

func dockerOutputEnv(env []string, timeout time.Duration, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), timeout)
	defer cancel()

	cmd := exec.CommandContext(ctx, "docker", args...)
	if env != nil {
		cmd.Env = append(os.Environ(), env...)
	}

	out, err := cmd.CombinedOutput()

	return string(out), err
}
