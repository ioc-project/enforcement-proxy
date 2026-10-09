// Command propose publishes one held demo message before sender authorization.
// It belongs to the demo instrumentation, not the enforcement adapter.
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strings"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/oxp"
)

type input struct {
	Source      string          `json:"source"`
	Destination string          `json:"destination"`
	Parent      string          `json:"parent"`
	Text        string          `json:"text"`
	Body        json.RawMessage `json:"body"`
}

func run() error {
	var in input
	d := json.NewDecoder(io.LimitReader(os.Stdin, 256*1024))
	d.DisallowUnknownFields()
	if err := d.Decode(&in); err != nil {
		return err
	}
	mas, err := os.ReadFile("/demo-state/mas-id")
	if err != nil {
		return err
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	c := oxp.Client{APIURL: os.Getenv("OXP_API_URL"), OTLPURL: os.Getenv("OXP_OTLP_URL")}
	p, err := c.Begin(ctx, oxp.Reference{MASID: strings.TrimSpace(string(mas)), Source: in.Source, Destination: in.Destination}, in.Parent)
	if err != nil {
		return err
	}
	defer p.Close()
	if err := p.Publish(ctx, in.Text, in.Body); err != nil {
		return err
	}
	if err := c.WaitVisible(ctx, p.SpanID); err != nil {
		return err
	}
	return json.NewEncoder(os.Stdout).Encode(map[string]string{"trace_id": p.TraceID, "span_id": p.SpanID})
}

func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "demo OXP publication failed:", err)
		os.Exit(1)
	}
}
