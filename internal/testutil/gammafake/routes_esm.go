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

// esm routes. Connections are a writable store that, like 4.14.3, never
// answers with a SASL secret.
func init() {
	register("esm", func(s *Server) {
		esm := observeGamma + "/modules/esm/kafka-explorer"
		conns := newObserveStore()

		s.Handle(http.MethodGet, esm+"/connections", func(*http.Request) Response { return observeJSON(200, conns.page()) })
		s.Handle(http.MethodPost, esm+"/connections", func(r *http.Request) Response {
			body := observeBody(r)
			if conns.named(body["name"]) {
				// 4.14.3 refuses a second connection with a name.
				return observeJSON(409, map[string]any{"message": "Connection name already used", "technicalCode": "CONFLICT"})
			}

			return observeJSON(201, observeStripSecret(conns.create(body, "conn")))
		})
		s.Handle(http.MethodGet, esm+"/connections/{id}", func(r *http.Request) Response {
			if m, ok := conns.get(observeSeg(r, -1)); ok {
				return observeJSON(200, observeStripSecret(m))
			}

			return observeNotFound()
		})
		s.Handle(http.MethodPut, esm+"/connections/{id}", func(r *http.Request) Response {
			id := observeSeg(r, -1)
			body := observeBody(r)

			// A security block sent back without the secret keeps the
			// stored one; a PUT without a security block drops it.
			if old, ok := conns.get(id); ok {
				observeKeepSecret(old, body)
			}

			if !conns.put(id, body) {
				return observeNotFound()
			}

			m, _ := conns.get(observeSeg(r, -1))

			return observeJSON(200, observeStripSecret(m))
		})
		s.Handle(http.MethodDelete, esm+"/connections/{id}", func(r *http.Request) Response {
			if conns.del(observeSeg(r, -1)) {
				return Response{Status: http.StatusNoContent}
			}

			return observeNotFound()
		})
		s.Handle(http.MethodGet, esm+"/connections/schema", JSON(`{"type":"object","properties":{"security":{"type":"object"}}}`))
		s.Handle(http.MethodGet, esm+"/connections/{id}/permissions", JSON(`{"CONFIGURATION":["C","R","U","D"],"MEMBER":["C","R","U","D"]}`))
		newESMAccess().routes(s, esm)
		s.Handle(http.MethodPost, esm+"/connections/_test", func(r *http.Request) Response {
			if observeMissingSecret(observeBody(r)) {
				return observeJSON(400, map[string]any{"message": "security.sasl.mechanism.username and password are required", "technicalCode": "INVALID_PARAMETERS"})
			}

			return observeJSON(200, map[string]any{"clusterId": "cluster-1", "brokerCount": 1})
		})
		observeExplorer(s, esm, conns)
	})
}

// named reports a stored item whose name is name.
func (st *observeStore) named(name any) bool {
	st.mu.Lock()
	defer st.mu.Unlock()

	for _, m := range st.items {
		if m["name"] == name {
			return true
		}
	}

	return false
}

// observeStripSecret drops the SASL secret fields from a stored connection.
func observeStripSecret(m map[string]any) map[string]any {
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

// observeSecretKeys are the SASL mechanism fields that hold a secret.
var observeSecretKeys = map[string]string{
	"PLAIN": "password", "SCRAM-SHA-256": "password", "SCRAM-SHA-512": "password",
	"OAUTHBEARER": "clientSecret", "OAUTHBEARER_TOKEN": "token",
}

func observeMechanism(m map[string]any) map[string]any {
	sec, _ := m["security"].(map[string]any)
	sasl, _ := sec["sasl"].(map[string]any)
	mech, _ := sasl["mechanism"].(map[string]any)

	return mech
}

// observeMissingSecret reports a SASL mechanism whose secret field is empty.
func observeMissingSecret(m map[string]any) bool {
	mech := observeMechanism(m)
	kind, _ := mech["type"].(string)

	key, ok := observeSecretKeys[kind]
	if !ok {
		return false
	}

	v, _ := mech[key].(string)

	return v == ""
}

// observeKeepSecret copies the stored secret into a PUT body whose mechanism
// (same type) was sent without it.
func observeKeepSecret(old, body map[string]any) {
	sent, stored := observeMechanism(body), observeMechanism(old)
	if sent == nil || stored == nil || sent["type"] != stored["type"] {
		return
	}

	kind, _ := sent["type"].(string)
	if key, ok := observeSecretKeys[kind]; ok && sent[key] == nil && stored[key] != nil {
		sent[key] = stored[key]
	}
}

// observeExplorerAnswer answers one explorer read of a known connection.
func observeExplorerAnswer(op string, r *http.Request, body map[string]any, answer string) Response {
	if resp, ok := observeExplorerList(op, r, body); ok {
		return resp
	}

	if resp, ok := observeTopicOp(op, r, body); ok {
		return resp
	}

	if op == "describe-consumer-group" {
		return observeDescribeGroup(body)
	}

	if op == "describe-broker" && intOf(body["brokerId"]) != 0 {
		// 4.14.3: a broker id the cluster does not have.
		return observeJSON(400, map[string]any{"message": "Invalid parameters", "technicalCode": "INVALID_PARAMETERS"})
	}

	return Response{Status: http.StatusOK, Body: []byte(answer)}
}

// observeExplorer serves the explorer reads with the keys recorded live (a
// Kafka fixture). A known connection whose SASL mechanism lost its secret
// answers 502 AUTHENTICATION_FAILED, like a broker refusing the login. An
// unknown connection is 404 NOT_FOUND and a broker id other than 0 is 400
// INVALID_PARAMETERS, as on 4.14.3.
func observeExplorer(s *Server, esm string, conns *observeStore) {
	answers := map[string]string{
		"describe-cluster": `{"clusterId":"cluster-1","controller":{"id":0,"host":"broker.example.com","port":9092},` +
			`"nodes":[{"id":0,"host":"broker.example.com","port":9092,"leaderPartitions":2,"replicaPartitions":2,"logDirSize":1}],"totalPartitions":2,"totalTopics":1}`,
		"describe-broker": `{"id":0,"host":"broker.example.com","port":9092,"isController":true,"leaderPartitions":2,"replicaPartitions":2,` +
			`"logDirSize":1,"logDirEntries":[],"configs":[]}`,
	}

	// Answered by observeExplorerList / observeDescribeGroup (routes_esm_explorer.go)
	// and observeTopicOp (routes_esm_topics.go).
	for _, op := range []string{"list-topics", "list-consumer-groups", "describe-consumer-group", "describe-topic", "browse-messages"} {
		answers[op] = ""
	}

	for op, answer := range answers {
		s.Handle(http.MethodPost, esm+"/"+op, func(r *http.Request) Response {
			body := observeBody(r)
			conn, _ := body["connectionId"].(string)

			m, ok := conns.get(conn)
			if !ok {
				// 4.14.3: a connection id it does not have.
				return observeJSON(404, map[string]any{"message": "Connection not found", "technicalCode": "NOT_FOUND"})
			}

			if observeMissingSecret(m) {
				return observeJSON(502, map[string]any{"message": "Authentication failed", "technicalCode": "AUTHENTICATION_FAILED"})
			}

			return observeExplorerAnswer(op, r, body, answer)
		})
	}
}
