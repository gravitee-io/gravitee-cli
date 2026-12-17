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

package model_test

import (
	"strings"
	"testing"

	"gravitee.io/gctl/cmd/ai/llmproxy/kit/kittest"
)

const (
	pid    = "a0ab5bf4-3feb-5efb-a13e-3ff5933839c4"
	mid    = "11111111-aaaa-4bbb-8ccc-000000000001"
	mid2   = "11111111-aaaa-4bbb-8ccc-000000000002"
	provs  = kittest.AIM + "/providers"
	prov   = provs + "/" + pid
	modelP = prov + "/models/" + mid
)

func provider(models string) string {
	return `{"id":"` + pid + `","name":"p","slug":"p","visibility":"RESTRICTED","connection":{"type":"openai-compatible","targetUri":"https://llm.example.com/v1","headerNames":[]},"models":[` + models + `]}`
}

func m1(price string) string {
	p := ""
	if price != "" {
		p = `,"pricingOverride":` + price
	}

	return `{"id":"` + mid + `","name":"m1","taskType":"CHAT"` + p + `}`
}

func TestListAndGet(t *testing.T) {
	fk := kittest.New().On("GET", provs+"/models", 200, kittest.Fixture(t, "aim.providers.models")).
		On("GET", prov+"/models/"+mid, 200, kittest.Fixture(t, "aim.provider.model"))

	r := kittest.Run(t, fk, "model", "list", "-o", "table").WantCode(t, 0)
	if !strings.Contains(r.Stdout, "INPUT/1M") || !strings.Contains(r.Stdout, "40") {
		t.Fatalf("table = %s", r.Stdout)
	}

	// --provider reads every page and filters on the client.
	fk.Reset()
	all := kittest.Run(t, fk, "model", "list", "--provider", pid).WantCode(t, 0).JSON(t)
	if data, _ := all["data"].([]any); len(data) != 3 {
		t.Fatalf("filtered = %d, want 3", len(data))
	}

	if c := fk.Calls(); len(c) != 1 || !strings.Contains(c[0].Query, "perPage=100") {
		t.Fatalf("calls = %v", c)
	}

	none := kittest.Run(t, fk, "model", "list", "--provider", "other").WantCode(t, 0).JSON(t)
	if data, _ := none["data"].([]any); len(data) != 0 {
		t.Fatalf("filtered = %v", data)
	}

	kittest.Run(t, fk, "model", "get", pid, mid).WantCode(t, 0)
	kittest.Run(t, fk, "model", "get", pid).WantCode(t, 2)
}

// Mutant "accept --input-per-1m abc": malformed and negative prices exit 2
// before any call.
func TestPriceFlagsAreValidatedFirst(t *testing.T) {
	fk := kittest.New()

	for _, args := range [][]string{
		{"--input-per-1m", "abc", "--output-per-1m", "1"},
		{"--input-per-1m", "-1", "--output-per-1m", "1"},
		{"--input-per-1m", "1e3", "--output-per-1m", "1"},
		{"--input-per-1m", "1"},
		{"--input-per-1m", "1", "--output-per-1m", "2", "--currency", "usd"},
		{"--clear", "--input-per-1m", "1", "--output-per-1m", "2"},
		{},
	} {
		kittest.Run(t, fk, append([]string{"model", "price", pid, mid}, args...)...).WantCode(t, 2)
	}

	kittest.AssertNoCalls(t, fk)
}

func priceFake(initial string) *kittest.Fake {
	stored := initial

	return kittest.New().
		Handle("GET", prov, func(kittest.Call) (int, string) { return 200, provider(m1(stored)) }).
		Handle("PUT", modelP, func(c kittest.Call) (int, string) {
			b := kittest.Obj(c.Body)
			if b["clearPricingOverride"] == true {
				stored = ""
			} else {
				p := kittest.Obj(b["pricingOverride"])
				stored = kittest.Must(map[string]any{"inputPer1M": p["inputPer1M"], "outputPer1M": p["outputPer1M"], "currency": p["currency"], "updatedAt": "t"})
			}

			return 200, `{}`
		})
}

// Read-back: the after state is the provider GET's models[].pricingOverride
// (SB-LLM-3), and a second identical run makes no PUT.
func TestPriceReadBackAndIdempotence(t *testing.T) {
	fk := priceFake("")

	r := kittest.Run(t, fk, "model", "price", pid, mid, "--input-per-1m", "0.5", "--output-per-1m", "1.5").WantCode(t, 0).JSON(t)
	after := kittest.Obj(r["after"])

	if r["status"] != "priced" || r["before"] != nil || after["inputPer1M"] != 0.5 || after["currency"] != "USD" {
		t.Fatalf("result = %v", r)
	}

	fk.Reset()
	if r = kittest.Run(t, fk, "model", "price", pid, mid, "--input-per-1m", "0.50", "--output-per-1m", "1.5").WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
		t.Fatalf("second run = %v", r)
	}

	kittest.AssertNoMutations(t, fk)
}

// Mutant "model price --clear is marked W": --clear and a 0 price plan as
// dangerous and are refused without a token.
func TestPriceClearAndZeroAreDangerous(t *testing.T) {
	fk := priceFake(`{"inputPer1M":1,"outputPer1M":2,"currency":"USD"}`)

	tier, _, _ := kittest.Run(t, fk, "model", "price", pid, mid, "--clear", "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "dangerous" {
		t.Fatalf("--clear tier %s", tier)
	}

	kittest.Run(t, fk, "model", "price", pid, mid, "--clear").Refused(t)
	kittest.Run(t, fk, "model", "price", pid, mid, "--input-per-1m", "0", "--output-per-1m", "2").Refused(t)
	kittest.AssertNoMutations(t, fk)

	tier, _, _ = kittest.Run(t, fk, "model", "price", pid, mid, "--input-per-1m", "3", "--output-per-1m", "4", "--dry-run").WantCode(t, 0).Plan(t)
	if tier != "write" {
		t.Fatalf("a positive price tier %s", tier)
	}

	_, done := kittest.Confirmed(t, fk, "model", "price", pid, mid, "--clear")
	if r := done.WantCode(t, 0).JSON(t); r["status"] != "cleared" || r["after"] != nil {
		t.Fatalf("clear = %v", r)
	}
}

func TestPriceReadBackMismatchIsExit6(t *testing.T) {
	fk := kittest.New().On("GET", prov, 200, provider(m1(""))).On("PUT", modelP, 200, `{}`)

	kittest.Run(t, fk, "model", "price", pid, mid, "--input-per-1m", "1", "--output-per-1m", "2").WantCode(t, 6)
	kittest.Run(t, fk, "model", "price", pid, mid2, "--input-per-1m", "1", "--output-per-1m", "2").WantCode(t, 5)
}

func TestAddRemoveUpdate(t *testing.T) {
	models := m1("")
	fk := kittest.New().
		Handle("GET", prov, func(kittest.Call) (int, string) { return 200, provider(models) }).
		Handle("PUT", prov, func(c kittest.Call) (int, string) {
			var parts []string
			for _, m := range kittest.List(kittest.Obj(c.Body)["models"]) {
				mm := kittest.Obj(m)
				idOf := map[string]string{"m1": mid, "m2": mid2}[kittest.Str(mm["name"])]
				parts = append(parts, `{"id":"`+idOf+`","name":"`+kittest.Str(mm["name"])+`","taskType":"CHAT"}`)
			}

			models = strings.Join(parts, ",")

			return 200, `{}`
		})

	r := kittest.Run(t, fk, "model", "add", pid, "--name", "m2").WantCode(t, 0).JSON(t)
	if r["status"] != "added" || r["id"] != mid2 {
		t.Fatalf("add = %v", r)
	}

	conn := kittest.Obj(kittest.Obj(kittest.LastBody(t, fk, "PUT", prov))["connection"])
	if _, has := conn["headers"]; has {
		t.Fatal("model add sent a headers key (it would wipe the stored headers)")
	}

	// The same name again: no PUT.
	fk.Reset()
	if r = kittest.Run(t, fk, "model", "add", pid, "--name", "m2").WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
		t.Fatalf("second add = %v", r)
	}

	kittest.AssertNoMutations(t, fk)

	// remove is dangerous, refuses the last model and reads back.
	kittest.Run(t, fk, "model", "remove", pid, mid2).Refused(t)

	_, done := kittest.Confirmed(t, fk, "model", "remove", pid, mid2)
	if done.WantCode(t, 0).JSON(t)["status"] != "removed" {
		t.Fatal(done.Stdout)
	}

	fk.Reset()
	kittest.Run(t, fk, "model", "remove", pid, mid).WantCode(t, 2) // the last model
	kittest.AssertNoMutations(t, fk)

	kittest.Run(t, fk, "model", "add", pid, "--name", "m3", "--registry", "bad").WantCode(t, 2)
}

func TestUpdateModel(t *testing.T) {
	task := "CHAT"
	fk := kittest.New().
		Handle("GET", modelP, func(kittest.Call) (int, string) { return 200, `{"id":"` + mid + `","taskType":"` + task + `"}` }).
		Handle("PUT", modelP, func(c kittest.Call) (int, string) {
			task = kittest.Str(kittest.Obj(c.Body)["taskType"])

			return 200, `{}`
		})

	if r := kittest.Run(t, fk, "model", "update", pid, mid, "--task-type", "EMBEDDING").WantCode(t, 0).JSON(t); r["taskType"] != "EMBEDDING" {
		t.Fatalf("update = %v", r)
	}

	fk.Reset()
	if r := kittest.Run(t, fk, "model", "update", pid, mid, "--task-type", "EMBEDDING").WantCode(t, 0).JSON(t); r["status"] != "unchanged" {
		t.Fatalf("second update = %v", r)
	}

	kittest.AssertNoMutations(t, fk)
	kittest.Run(t, fk, "model", "update", pid, mid).WantCode(t, 2)
}
