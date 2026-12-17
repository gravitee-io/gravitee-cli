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

package apim

import (
	"encoding/json"
	"errors"
	"reflect"
	"strings"
	"testing"

	"gravitee.io/gctl/internal/client"
)

// sweepAnswer is a body every parser of the service accepts: a page, an
// object or an array depending on the route.
func sweepAnswer(path string) []byte {
	switch {
	case strings.Contains(path, "/instances?"):
		return []byte(`{"content":[{"id":"i1"}],"pageNumber":0,"pageElements":1,"totalElements":1}`)
	case strings.Contains(path, "/tokens"), strings.HasSuffix(path, "/configuration/tags"),
		strings.Contains(path, "/plugins/") && !strings.HasSuffix(path, "/schema"), strings.Contains(path, "/users?"),
		strings.HasSuffix(path, "/users"):
		return []byte(`[{"id":"x1","name":"n"}]`)
	case strings.Contains(path, "_verify/paths"):
		return []byte(`{"ok":false,"reason":"taken"}`)
	default:
		return []byte(`{"id":"x1","data":[{"id":"x1","name":"n","payload":"p","patch":"{\"password\":\"s3cr3t\"}"}],` +
			`"pagination":{"page":1,"perPage":10,"pageCount":1,"totalCount":1}}`)
	}
}

// argFor builds a usable argument of type t for a Service method.
func argFor(t reflect.Type) reflect.Value {
	switch t.Kind() {
	case reflect.String:
		return reflect.ValueOf("x1").Convert(t)
	case reflect.Int, reflect.Int64:
		return reflect.ValueOf(1).Convert(t)
	case reflect.Bool:
		return reflect.ValueOf(true)
	case reflect.Slice:
		if t.Elem().Kind() == reflect.Uint8 {
			return reflect.ValueOf(json.RawMessage(`{"name":"n"}`)).Convert(t)
		}

		s := reflect.MakeSlice(t, 1, 1)
		s.Index(0).Set(argFor(t.Elem()))

		return s
	case reflect.Struct:
		v := reflect.New(t).Elem()
		for i := range v.NumField() {
			if v.Field(i).CanSet() {
				v.Field(i).Set(argFor(v.Field(i).Type()))
			}
		}

		return v
	default:
		return reflect.Zero(t)
	}
}

// TestEveryServiceMethodSendsOneRequestAndPropagatesErrors calls every
// method of Service against a fake that answers each route, then against
// one that fails every call: each method must reach the client, return a
// non-nil error when the client fails, and never panic.
func TestEveryServiceMethodSendsOneRequestAndPropagatesErrors(t *testing.T) {
	var calls int

	okClient := &client.FakeClient{
		GetFunc:    func(p string) ([]byte, error) { calls++; return sweepAnswer(p), nil },
		PostFunc:   func(p string, _ any) ([]byte, error) { calls++; return sweepAnswer(p), nil },
		PutFunc:    func(p string, _ any) ([]byte, error) { calls++; return sweepAnswer(p), nil },
		PatchFunc:  func(p string, _ any) ([]byte, error) { calls++; return sweepAnswer(p), nil },
		DeleteFunc: func(string) error { calls++; return nil },
		GetWithETagFunc: func(p string) ([]byte, string, error) {
			calls++
			return sweepAnswer(p), `"1"`, nil
		},
	}

	boom := errors.New("boom")
	failClient := &client.FakeClient{
		GetFunc:         func(string) ([]byte, error) { return nil, boom },
		PostFunc:        func(string, any) ([]byte, error) { return nil, boom },
		PutFunc:         func(string, any) ([]byte, error) { return nil, boom },
		PatchFunc:       func(string, any) ([]byte, error) { return nil, boom },
		DeleteFunc:      func(string) error { return boom },
		GetWithETagFunc: func(string) ([]byte, string, error) { return nil, "", boom },
	}

	iface := reflect.TypeOf((*Service)(nil)).Elem()

	for i := range iface.NumMethod() {
		m := iface.Method(i)

		t.Run(m.Name, func(t *testing.T) {
			args := make([]reflect.Value, m.Type.NumIn())
			for j := range args {
				args[j] = argFor(m.Type.In(j))
			}

			before := calls
			reflect.ValueOf(newTestService(okClient)).MethodByName(m.Name).Call(args)

			// ResolveAPI passes a plain id through without a request.
			if calls == before && m.Name != "ResolveAPI" {
				t.Errorf("%s sent no request", m.Name)
			}

			out := reflect.ValueOf(newTestService(failClient)).MethodByName(m.Name).Call(args)
			last := out[len(out)-1]

			got, _ := last.Interface().(error)
			if m.Name != "ResolveAPI" && (got == nil || !strings.Contains(got.Error(), "boom")) {
				t.Errorf("%s did not return the client error", m.Name)
			}
		})
	}
}

// TestMockServiceForwardsOrRefuses: every MockService method calls its
// injected function when set, and returns an "unexpected call" error when
// not, so a test never passes on a call it did not script.
func TestMockServiceForwardsOrRefuses(t *testing.T) {
	iface := reflect.TypeOf((*Service)(nil)).Elem()

	empty := &MockService{}
	scripted := &MockService{}
	sv := reflect.ValueOf(scripted).Elem()

	called := map[string]bool{}

	for i := range sv.NumField() {
		field := sv.Field(i)
		name := sv.Type().Field(i).Name

		if field.Kind() != reflect.Func {
			continue
		}

		ft := field.Type()
		field.Set(reflect.MakeFunc(ft, func([]reflect.Value) []reflect.Value {
			called[name] = true

			out := make([]reflect.Value, ft.NumOut())
			for j := range out {
				out[j] = reflect.Zero(ft.Out(j))
			}

			return out
		}))
	}

	for i := range iface.NumMethod() {
		m := iface.Method(i)

		args := make([]reflect.Value, m.Type.NumIn())
		for j := range args {
			args[j] = argFor(m.Type.In(j))
		}

		out := reflect.ValueOf(empty).MethodByName(m.Name).Call(args)
		// ResolveAPI passes the value through when unscripted, by design.
		if last := out[len(out)-1]; last.IsNil() && m.Name != "ResolveAPI" {
			t.Errorf("unscripted %s returned no error", m.Name)
		}

		before := len(called)
		out = reflect.ValueOf(scripted).MethodByName(m.Name).Call(args)

		if last := out[len(out)-1]; !last.IsNil() || len(called) == before {
			t.Errorf("scripted %s did not forward to its function", m.Name)
		}
	}
}
