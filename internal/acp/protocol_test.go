package acp

import (
	"encoding/json"
	"testing"
)

func TestNewSessionResultMixedConfigOptions(t *testing.T) {
	// Some agents mix select menus with a boolean toggle.
	raw := json.RawMessage(`{
		"sessionId": "s-1",
		"configOptions": [
			{"id":"mode","name":"Mode","type":"select","currentValue":"build","options":[{"value":"build","name":"Build"}]},
			{"id":"model","name":"Model","type":"select","currentValue":"vendor/model","options":[{"value":"vendor/model","name":"Model"}]},
			{"id":"autoApprove","name":"Auto approve","type":"boolean","currentValue":true}
		]
	}`)
	var res NewSessionResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatalf("unmarshal: %v", err)
	}
	if res.SessionID != "s-1" || len(res.ConfigOptions) != 3 {
		t.Fatalf("result: %+v", res)
	}
	if got := res.ConfigOptions[0].CurrentValue; got != "build" {
		t.Fatalf("select currentValue = %q", got)
	}
	b := res.ConfigOptions[2]
	if b.Type != "boolean" || b.CurrentValue != "true" || len(b.Options) != 0 {
		t.Fatalf("boolean option = %+v", b)
	}
}

func TestElicitationSchemaKeepsPropertyOrder(t *testing.T) {
	raw := json.RawMessage(`{
		"type":"object",
		"properties":{
			"pm":{"type":"string","oneOf":[{"const":"bun","title":"Bun"},{"const":"npm","title":"npm"}]},
			"note":{"type":"string","title":"备注","default":"hello"}
		},
		"required":["pm"]
	}`)
	schema := ParseElicitationSchema(raw)
	if len(schema.Properties) != 2 {
		t.Fatalf("properties: %+v", schema.Properties)
	}
	if schema.Properties[0].Name != "pm" || schema.Properties[1].Name != "note" {
		t.Fatalf("order: %q, %q", schema.Properties[0].Name, schema.Properties[1].Name)
	}
	opts := schema.Properties[0].Options()
	if len(opts) != 2 || opts[0].Const != "bun" || opts[0].Title != "Bun" {
		t.Fatalf("oneOf options: %+v", opts)
	}
	if len(schema.Required) != 1 || schema.Required[0] != "pm" {
		t.Fatalf("required: %v", schema.Required)
	}
	var def string
	if err := json.Unmarshal(schema.Properties[1].Default, &def); err != nil || def != "hello" {
		t.Fatalf("default: %q, %v", def, err)
	}
}

func TestElicitationSchemaEnum(t *testing.T) {
	schema := ParseElicitationSchema(json.RawMessage(`{
		"type":"object",
		"properties":{"mode":{"type":"string","enum":["a","b"],"enumNames":["甲","乙"]}}
	}`))
	opts := schema.Properties[0].Options()
	if len(opts) != 2 || opts[1].Const != "b" || opts[1].Title != "乙" {
		t.Fatalf("enum options: %+v", opts)
	}
}

func TestParseConfigOptionsBooleanFalse(t *testing.T) {
	opts := ParseConfigOptions(json.RawMessage(`[
		{"id":"think","name":"Think","type":"boolean","currentValue":false}
	]`))
	if len(opts) != 1 || opts[0].CurrentValue != "false" || opts[0].Type != "boolean" {
		t.Fatalf("options = %+v", opts)
	}
}
