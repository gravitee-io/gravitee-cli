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

package gamma

import (
	"errors"
	"reflect"
	"strings"
	"testing"
)

// Every area double in MockService honours one contract (platform
// completion, coverage floor): for each XFunc field there is a method X
// that, with the field unset, fails with errNotMocked, and with the field
// set, calls it exactly once with the arguments it was given and returns
// its results.
func TestEveryMockMethodDelegatesToItsFunc(t *testing.T) {
	sentinel := errors.New("sentinel")
	errType := reflect.TypeFor[error]()

	m := &MockService{}
	mv := reflect.ValueOf(m)
	sv := mv.Elem()

	checked := 0

	for i := range sv.NumField() {
		area := sv.Field(i)
		if area.Kind() != reflect.Struct {
			continue
		}

		for j := range area.NumField() {
			field := area.Type().Field(j)
			if !strings.HasSuffix(field.Name, "Func") || field.Type.Kind() != reflect.Func {
				continue
			}

			name := strings.TrimSuffix(field.Name, "Func")

			method := mv.MethodByName(name)
			if !method.IsValid() {
				t.Errorf("%s.%s has no method %s", sv.Type().Field(i).Name, field.Name, name)

				continue
			}

			args := sampleArgs(field.Type)
			ft := field.Type
			returnsErr := ft.NumOut() > 0 && ft.Out(ft.NumOut()-1) == errType

			// Unset: errNotMocked (when the method returns an error).
			area.Field(j).SetZero()

			if out := method.Call(args); returnsErr && !permissiveByDefault[name] && !errors.Is(asErr(out[len(out)-1]), errNotMocked) {
				t.Errorf("%s with no func: %v, want errNotMocked", name, out[len(out)-1])
			}

			// Set: called once with the same arguments; its results come back.
			calls := 0
			fn := reflect.MakeFunc(ft, func(in []reflect.Value) []reflect.Value {
				calls++

				for k := range in {
					if !reflect.DeepEqual(in[k].Interface(), args[k].Interface()) {
						t.Errorf("%s: argument %d changed on the way to the func", name, k)
					}
				}

				res := make([]reflect.Value, ft.NumOut())
				for k := range res {
					res[k] = reflect.Zero(ft.Out(k))
				}

				if returnsErr {
					res[len(res)-1] = reflect.ValueOf(&sentinel).Elem()
				}

				return res
			})

			area.Field(j).Set(fn)

			out := method.Call(args)
			if calls != 1 {
				t.Errorf("%s called its func %d times, want 1", name, calls)
			}

			if returnsErr && !errors.Is(asErr(out[len(out)-1]), sentinel) {
				t.Errorf("%s did not return its func's error", name)
			}

			area.Field(j).SetZero()

			checked++
		}
	}

	if checked < 300 {
		t.Fatalf("only %d mock methods checked; the walk over MockService is broken", checked)
	}
}

// permissiveByDefault are the doubles that succeed when unset, by design:
// CheckRequires gates every leaf, so an unset requirement check passes.
var permissiveByDefault = map[string]bool{"CheckRequires": true}

// sampleArgs builds distinct non-zero arguments for a func type, so a double
// that drops or swaps an argument is caught.
func sampleArgs(ft reflect.Type) []reflect.Value {
	args := make([]reflect.Value, ft.NumIn())

	for k := range args {
		v := reflect.New(ft.In(k)).Elem()

		switch v.Kind() {
		case reflect.String:
			v.SetString("arg" + strings.Repeat("x", k))
		case reflect.Int, reflect.Int64, reflect.Int32:
			v.SetInt(int64(k + 1))
		case reflect.Bool:
			v.SetBool(true)
		case reflect.Slice:
			if ft.In(k).Elem().Kind() == reflect.String {
				v.Set(reflect.ValueOf([]string{"s" + strings.Repeat("x", k)}).Convert(ft.In(k)))
			}
		case reflect.Interface:
			if reflect.TypeFor[map[string]any]().Implements(ft.In(k)) {
				v.Set(reflect.ValueOf(map[string]any{"k": k}))
			}
		}

		args[k] = v
	}

	return args
}

func asErr(v reflect.Value) error {
	err, _ := v.Interface().(error)

	return err
}
