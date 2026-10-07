package main

import (
	"context"
	"encoding/json"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

type hostSender struct{}

func (hostSender) SendMessage(ctx context.Context, request *a2a.SendMessageRequest) (a2a.SendMessageResult, error) {
	body, err := json.Marshal(request.Message)
	if err != nil {
		return nil, err
	}
	metadata, _ := hostipc.MetadataFromContext(ctx)
	text, err := hostipc.Send(ctx, env("HOST_SOCKET", "/run/host/send.sock"), "loan-advisor", string(body), metadata["traceparent"])
	if err != nil {
		return nil, err
	}
	return a2a.NewMessage(a2a.MessageRoleAgent, a2a.NewTextPart(text)), nil
}
