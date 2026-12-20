package strictjson

import (
	"strings"
	"testing"
)

type sample struct {
	Name   string `json:"name"`
	Number int    `json:"number"`
	Nested *inner `json:"nested,omitempty"`
}

type inner struct {
	Value string `json:"value"`
}

func TestStrictDecodeRejectsAmbiguousOrIncompleteInput(t *testing.T) {
	valid := []byte(`{"name":"ok","number":0,"nested":{"value":"v"}}`)
	var got sample
	if err := Decode(valid, &got); err != nil || got.Name != "ok" || got.Number != 0 {
		t.Fatalf("valid input rejected: %+v %v", got, err)
	}
	cases := map[string]string{
		"duplicate top-level":  `{"name":"a","name":"b","number":1}`,
		"duplicate nested":     `{"name":"a","number":1,"nested":{"value":"a","value":"b"}}`,
		"duplicate folded key": `{"name":"a","Name":"b","number":1}`,
		"unknown field":        `{"name":"a","number":1,"extra":true}`,
		"trailing data":        `{"name":"a","number":1} {"name":"b","number":2}`,
		"wrong type":           `{"name":"a","number":"not-a-number"}`,
	}
	for name, body := range cases {
		t.Run(name, func(t *testing.T) {
			var dst sample
			if err := Decode([]byte(body), &dst); err == nil {
				t.Fatal("expected strict decode failure")
			}
		})
	}
	if err := Decode([]byte(strings.Repeat(" ", 10)), &sample{}); err == nil {
		t.Fatal("empty document must fail")
	}
	if err := Decode([]byte(`{"name":"a","number":1}`), &map[string]any{}); err != nil {
		t.Fatal("valid generic object unexpectedly rejected")
	}
}
