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
	"net/http"
	"time"
)

// Fault is a scripted failure for one route ("METHOD template").
type Fault struct {
	// Body is served with Status; BodyFixture, when set, wins.
	Body        []byte
	BodyFixture string
	// Status, when non-zero, replaces the route's answer.
	Status int
	// Delay sleeps before answering (or before the reset/truncation).
	Delay time.Duration
	// Reset closes the connection without answering.
	Reset bool
	// Truncate announces a longer body than it sends, then closes.
	Truncate bool
	// Times limits how often the fault fires; 0 means always.
	Times int
	fired int
}

// Fault scripts a failure for a route template, e.g.
// s.Fault("GET", "/gamma/organizations/{org}/environments/{env}/modules", gammafake.Fault{Status: 503}).
func (s *Server) Fault(method, template string, f Fault) {
	s.mu.Lock()
	defer s.mu.Unlock()

	key := method + " " + template
	s.faults[key] = append(s.faults[key], &f)
}

func (s *Server) takeFault(key string) *Fault {
	s.mu.Lock()
	defer s.mu.Unlock()

	for _, f := range s.faults[key] {
		if f.Times == 0 || f.fired < f.Times {
			f.fired++

			return f
		}
	}

	return nil
}

func (f *Fault) apply(_ *Server, w http.ResponseWriter, r *http.Request) {
	if f.Delay > 0 {
		select {
		case <-time.After(f.Delay):
		case <-r.Context().Done():
			return
		}
	}

	switch {
	case f.Reset:
		hijackAndClose(w, nil)
	case f.Truncate:
		hijackAndClose(w, []byte("HTTP/1.1 200 OK\r\nContent-Type: application/json\r\nContent-Length: 1000\r\n\r\n{\"data\":["))
	default:
		body := f.Body
		if f.BodyFixture != "" {
			if resp, err := LoadFixture(f.BodyFixture); err == nil {
				body = resp.Body
			}
		}

		write(w, Response{Status: f.Status, Body: body})
	}
}

func hijackAndClose(w http.ResponseWriter, raw []byte) {
	hj, ok := w.(http.Hijacker)
	if !ok {
		return
	}

	conn, buf, err := hj.Hijack()
	if err != nil {
		return
	}

	if len(raw) > 0 {
		_, _ = buf.Write(raw)
		_ = buf.Flush()
	}

	_ = conn.Close()
}
