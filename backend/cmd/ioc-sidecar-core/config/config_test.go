package config

import (
	"testing"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

const validPluginJSON = `{"direction":"inbound","routes":[{"path":"/v1/chat","mas_id":"mas","source_agent_id":"source","destination_agent_id":"destination","protocol":"http","item_kind":"http","operating_model":"black-box"}]}`

func TestParseAcceptsEnvoyStringValue(t *testing.T) {
	any, err := anypb.New(wrapperspb.String(validPluginJSON))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(any)
	if err != nil || cfg.Direction != "inbound" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}

func TestParseRejectsNilAny(t *testing.T) {
	if _, err := Parse(nil); err == nil {
		t.Fatal("expected error for nil Any")
	}
}

func TestParseAcceptsRawJSONBytes(t *testing.T) {
	raw := &anypb.Any{TypeUrl: "type.googleapis.com/google.protobuf.BytesValue", Value: []byte(validPluginJSON)}
	cfg, err := Parse(raw)
	if err != nil || cfg.Direction != "inbound" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}

func TestParseRejectsInvalidRawJSON(t *testing.T) {
	raw := &anypb.Any{TypeUrl: "type.googleapis.com/google.protobuf.BytesValue", Value: []byte(`not json`)}
	if _, err := Parse(raw); err == nil {
		t.Fatal("expected error for invalid JSON in raw bytes")
	}
}
