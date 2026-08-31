package config

import (
	"testing"

	"google.golang.org/protobuf/types/known/anypb"
	"google.golang.org/protobuf/types/known/wrapperspb"
)

func TestParseAcceptsEnvoyStringValue(t *testing.T) {
	any, err := anypb.New(wrapperspb.String(`{"direction":"inbound","routes":[{"path":"/v1/chat","mas_id":"mas","source_agent_id":"source","destination_agent_id":"destination","protocol":"http","item_kind":"http","operating_model":"black-box"}]}`))
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := Parse(any)
	if err != nil || cfg.Direction != "inbound" {
		t.Fatalf("config=%#v err=%v", cfg, err)
	}
}
