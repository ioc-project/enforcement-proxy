package enforcement

import (
	"context"
	"errors"
	"reflect"
	"testing"

	req "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/core/request"
	cf "github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/pkg/cfenforcement"
)

type client struct {
	action req.Action
	err    error
	got    cf.Request
}

func (c *client) GetDisposition(_ context.Context, in cf.Request) (req.Action, error) {
	c.got = in
	return c.action, c.err
}

func (c *client) Close() error { return nil }

func TestGetDispositionReturnsOnlyAllowOrBlock(t *testing.T) {
	for _, action := range []req.Action{req.ActionAllow, req.ActionBlock} {
		t.Run(string(action), func(t *testing.T) {
			client := &client{action: action}
			got, err := (Service{Client: client}).GetDisposition(context.Background(), Request{
				MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "trace", Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP},
			})
			if err != nil || got != action {
				t.Fatalf("action=%q err=%v", got, err)
			}
			if !reflect.DeepEqual(client.got, cf.Request{MASID: "mas", SourceAgentID: "source", DestinationAgentID: "destination", TraceID: "trace", Extra: map[string]string{cf.KeyTransport: cf.TransportHTTP}}) {
				t.Fatalf("CF request=%#v", client.got)
			}
		})
	}
}

func TestGetDispositionRejectsDeferredActions(t *testing.T) {
	for _, action := range []req.Action{req.ActionModify, req.ActionInject, req.ActionUnspecified} {
		t.Run(string(action), func(t *testing.T) {
			_, err := (Service{Client: &client{action: action}}).GetDisposition(context.Background(), Request{})
			if !errors.Is(err, ErrUnsupportedDisposition) {
				t.Fatalf("error=%v", err)
			}
		})
	}
}

func TestGetDispositionRejectsUnknownCFAction(t *testing.T) {
	_, err := (Service{Client: &client{err: cf.ErrUnsupportedAction}}).GetDisposition(context.Background(), Request{})
	if !errors.Is(err, ErrUnsupportedDisposition) {
		t.Fatalf("error=%v", err)
	}
}

func TestGetDispositionForwardsSLIMMetadata(t *testing.T) {
	extra := map[string]string{cf.KeyTransport: cf.TransportSLIM, cf.KeyItemKind: cf.ItemKindL9Message, cf.KeySLIMSource: "org/ns/source", cf.KeySLIMDestination: "org/ns/target", cf.KeySLIMSessionID: "session"}
	client := &client{action: req.ActionAllow}
	if _, err := (Service{Client: client}).GetDisposition(context.Background(), Request{Extra: extra}); err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(client.got.Extra, extra) {
		t.Fatalf("metadata=%v", client.got.Extra)
	}
}

func TestGetDispositionPreservesMetadataValidationError(t *testing.T) {
	_, err := (Service{Client: &client{err: cf.ErrInvalidExtra}}).GetDisposition(context.Background(), Request{})
	if !errors.Is(err, cf.ErrInvalidExtra) {
		t.Fatalf("error=%v", err)
	}
}
