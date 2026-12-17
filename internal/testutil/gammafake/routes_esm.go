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

import "net/http"

// esm routes (owner: wp12-observe). Connections are a writable store that,
// like 4.14.3 (spikes.md SB-ESM-1), never answers with a SASL secret.
func init() {
	register("esm", func(s *Server) {
		esm := wp12Gamma + "/modules/esm/kafka-explorer"
		conns := newWP12Store()

		s.Handle(http.MethodGet, esm+"/connections", func(*http.Request) Response { return wp12JSON(200, conns.page()) })
		s.Handle(http.MethodPost, esm+"/connections", func(r *http.Request) Response {
			body := wp12Body(r)
			if conns.named(body["name"]) {
				// 4.14.3 refuses a second connection with a name (spike WP12-C2-1).
				return wp12JSON(409, map[string]any{"message": "Connection name already used", "technicalCode": "CONFLICT"})
			}

			return wp12JSON(201, wp12StripSecret(conns.create(body, "conn")))
		})
		s.Handle(http.MethodGet, esm+"/connections/{id}", func(r *http.Request) Response {
			if m, ok := conns.get(wp12Seg(r, -1)); ok {
				return wp12JSON(200, wp12StripSecret(m))
			}

			return wp12NotFound()
		})
		s.Handle(http.MethodPut, esm+"/connections/{id}", func(r *http.Request) Response {
			id := wp12Seg(r, -1)
			body := wp12Body(r)

			// A security block sent back without the secret keeps the
			// stored one; a PUT without a security block drops it
			// (spike WP12-C3-1).
			if old, ok := conns.get(id); ok {
				wp12KeepSecret(old, body)
			}

			if !conns.put(id, body) {
				return wp12NotFound()
			}

			m, _ := conns.get(wp12Seg(r, -1))

			return wp12JSON(200, wp12StripSecret(m))
		})
		s.Handle(http.MethodDelete, esm+"/connections/{id}", func(r *http.Request) Response {
			if conns.del(wp12Seg(r, -1)) {
				return Response{Status: http.StatusNoContent}
			}

			return wp12NotFound()
		})
		s.Handle(http.MethodGet, esm+"/connections/schema", JSON(`{"type":"object","properties":{"security":{"type":"object"}}}`))
		s.Handle(http.MethodGet, esm+"/connections/{id}/permissions", JSON(`{"CONFIGURATION":["C","R","U","D"],"MEMBER":["C","R","U","D"]}`))
		newESMAccess().routes(s, esm)
		s.Handle(http.MethodPost, esm+"/connections/_test", func(r *http.Request) Response {
			if wp12MissingSecret(wp12Body(r)) {
				return wp12JSON(400, map[string]any{"message": "security.sasl.mechanism.username and password are required", "technicalCode": "INVALID_PARAMETERS"})
			}

			return wp12JSON(200, map[string]any{"clusterId": "cluster-1", "brokerCount": 1})
		})
		wp12Explorer(s, esm, conns)
	})
}

// named reports a stored item whose name is name.
func (st *wp12Store) named(name any) bool {
	st.mu.Lock()
	defer st.mu.Unlock()

	for _, m := range st.items {
		if m["name"] == name {
			return true
		}
	}

	return false
}

// wp12StripSecret drops the SASL secret fields from a stored connection.
func wp12StripSecret(m map[string]any) map[string]any {
	out := map[string]any{}
	for k, v := range m {
		out[k] = v
	}

	sec, _ := out["security"].(map[string]any)
	sasl, _ := sec["sasl"].(map[string]any)
	mech, _ := sasl["mechanism"].(map[string]any)

	if mech != nil {
		clean := map[string]any{}

		for k, v := range mech {
			if k != "password" && k != "clientSecret" && k != "token" {
				clean[k] = v
			}
		}

		out["security"] = map[string]any{"protocol": sec["protocol"], "sasl": map[string]any{"mechanism": clean}}
	}

	return out
}

// wp12SecretKeys are the SASL mechanism fields that hold a secret.
var wp12SecretKeys = map[string]string{
	"PLAIN": "password", "SCRAM-SHA-256": "password", "SCRAM-SHA-512": "password",
	"OAUTHBEARER": "clientSecret", "OAUTHBEARER_TOKEN": "token",
}

func wp12Mechanism(m map[string]any) map[string]any {
	sec, _ := m["security"].(map[string]any)
	sasl, _ := sec["sasl"].(map[string]any)
	mech, _ := sasl["mechanism"].(map[string]any)

	return mech
}

// wp12MissingSecret reports a SASL mechanism whose secret field is empty.
func wp12MissingSecret(m map[string]any) bool {
	mech := wp12Mechanism(m)
	kind, _ := mech["type"].(string)

	key, ok := wp12SecretKeys[kind]
	if !ok {
		return false
	}

	v, _ := mech[key].(string)

	return v == ""
}

// wp12KeepSecret copies the stored secret into a PUT body whose mechanism
// (same type) was sent without it.
func wp12KeepSecret(old, body map[string]any) {
	sent, stored := wp12Mechanism(body), wp12Mechanism(old)
	if sent == nil || stored == nil || sent["type"] != stored["type"] {
		return
	}

	kind, _ := sent["type"].(string)
	if key, ok := wp12SecretKeys[kind]; ok && sent[key] == nil && stored[key] != nil {
		sent[key] = stored[key]
	}
}

// wp12ExplorerAnswer answers one explorer read of a known connection.
func wp12ExplorerAnswer(op string, r *http.Request, body map[string]any, answer string) Response {
	if resp, ok := wp12ExplorerList(op, r, body); ok {
		return resp
	}

	if resp, ok := wp12TopicOp(op, r, body); ok {
		return resp
	}

	if op == "describe-consumer-group" {
		return wp12DescribeGroup(body)
	}

	if op == "describe-broker" && intOf(body["brokerId"]) != 0 {
		// 4.14.3: a broker id the cluster does not have (spike WP12-R2S2).
		return wp12JSON(400, map[string]any{"message": "Invalid parameters", "technicalCode": "INVALID_PARAMETERS"})
	}

	return Response{Status: http.StatusOK, Body: []byte(answer)}
}

// wp12Explorer serves the explorer reads with the keys recorded live
// (spikes WP12-C3-1, a Kafka fixture). A known connection whose SASL
// mechanism lost its secret answers 502 AUTHENTICATION_FAILED, like a
// broker refusing the login. An unknown connection is 404 NOT_FOUND and a
// broker id other than 0 is 400 INVALID_PARAMETERS, as on 4.14.3.
func wp12Explorer(s *Server, esm string, conns *wp12Store) {
	answers := map[string]string{
		"describe-cluster": `{"clusterId":"cluster-1","controller":{"id":0,"host":"broker.example.com","port":9092},` +
			`"nodes":[{"id":0,"host":"broker.example.com","port":9092,"leaderPartitions":2,"replicaPartitions":2,"logDirSize":1}],"totalPartitions":2,"totalTopics":1}`,
		"describe-broker": `{"id":0,"host":"broker.example.com","port":9092,"isController":true,"leaderPartitions":2,"replicaPartitions":2,` +
			`"logDirSize":1,"logDirEntries":[],"configs":[]}`,
	}

	// Answered by wp12ExplorerList / wp12DescribeGroup (routes_esm_explorer.go)
	// and wp12TopicOp (routes_esm_topics.go).
	for _, op := range []string{"list-topics", "list-consumer-groups", "describe-consumer-group", "describe-topic", "browse-messages"} {
		answers[op] = ""
	}

	for op, answer := range answers {
		s.Handle(http.MethodPost, esm+"/"+op, func(r *http.Request) Response {
			body := wp12Body(r)
			conn, _ := body["connectionId"].(string)

			m, ok := conns.get(conn)
			if !ok {
				// 4.14.3: a connection id it does not have (spike WP12-R2S2).
				return wp12JSON(404, map[string]any{"message": "Connection not found", "technicalCode": "NOT_FOUND"})
			}

			if wp12MissingSecret(m) {
				return wp12JSON(502, map[string]any{"message": "Authentication failed", "technicalCode": "AUTHENTICATION_FAILED"})
			}

			return wp12ExplorerAnswer(op, r, body, answer)
		})
	}
}
