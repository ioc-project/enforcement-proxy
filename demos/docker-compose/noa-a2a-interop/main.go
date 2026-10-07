package main

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"iter"
	"log"
	"net/http"
	"strings"
	"sync"

	"github.com/a2aproject/a2a-go/v2/a2a"
	"github.com/a2aproject/a2a-go/v2/a2asrv"
	a2aslimrpc "github.com/agntcy/slim-a2a-go/a2aslimrpc/v1"
	slim "github.com/agntcy/slim-bindings-go"
)

const (
	probeNamespace = "acme"
	probeGroup     = "noa-a2a-interop"
	probeAgent     = "go-bridge"
	probeSecret    = "secretsecretsecretsecretsecretsecret"
)

type capture struct {
	MessageJSON        string `json:"json_base64"`
	Traceparent        string `json:"traceparent"`
	ObserveTraceparent string `json:"observe_traceparent"`
}

type recorder struct {
	mu       sync.RWMutex
	captured capture
}

func (r *recorder) set(c capture) {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.captured = c
}

func (r *recorder) get() capture {
	r.mu.RLock()
	defer r.mu.RUnlock()
	return r.captured
}

func captureMessage(message *a2a.Message) (capture, error) {
	if message == nil {
		return capture{}, errors.New("message is required")
	}
	body, err := json.Marshal(message)
	if err != nil {
		return capture{}, fmt.Errorf("marshal held message: %w", err)
	}
	return capture{
		MessageJSON:        base64.StdEncoding.EncodeToString(body),
		Traceparent:        stringMetadata(message.Metadata, "traceparent"),
		ObserveTraceparent: observeTraceparent(message.Metadata),
	}, nil
}

func stringMetadata(metadata map[string]any, key string) string {
	value, _ := metadata[key].(string)
	return value
}

func observeTraceparent(metadata map[string]any) string {
	observe, _ := metadata["observe"].(map[string]any)
	return stringMetadata(observe, "traceparent")
}

type executor struct{ recorder *recorder }

func (e *executor) Execute(_ context.Context, execution *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		if execution == nil || execution.Message == nil {
			yield(nil, errors.New("missing message"))
			return
		}
		captured, err := captureMessage(execution.Message)
		if err != nil {
			yield(nil, err)
			return
		}
		e.recorder.set(captured)
		if execution.StoredTask == nil && !yield(a2a.NewSubmittedTask(execution, execution.Message), nil) {
			return
		}
		if !yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateWorking, nil), nil) {
			return
		}
		if strings.Contains(messageText(execution.Message), "BLOCK") {
			failure := a2a.NewMessageForTask(a2a.MessageRoleAgent, execution, a2a.NewTextPart("blocked by enforcement"))
			yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateFailed, failure), nil)
			return
		}
		if !yield(a2a.NewArtifactEvent(execution, a2a.NewTextPart("schedule:09:00")), nil) {
			return
		}
		yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateCompleted, nil), nil)
	}
}

func (e *executor) Cancel(_ context.Context, execution *a2asrv.ExecutorContext) iter.Seq2[a2a.Event, error] {
	return func(yield func(a2a.Event, error) bool) {
		yield(a2a.NewStatusUpdateEvent(execution, a2a.TaskStateCanceled, nil), nil)
	}
}

func messageText(message *a2a.Message) string {
	var text []string
	for _, part := range message.Parts {
		if part != nil {
			text = append(text, part.Text())
		}
	}
	return strings.Join(text, "\n")
}

func main() {
	endpoint := flag.String("slim-endpoint", "http://slim:46357", "SLIM endpoint")
	metricsAddress := flag.String("metrics-address", ":8080", "probe HTTP address")
	flag.Parse()
	if err := serve(*endpoint, *metricsAddress); err != nil {
		log.Fatal(err)
	}
}

func serve(endpoint, metricsAddress string) error {
	slim.InitializeWithDefaults()
	service := slim.GetGlobalService()
	defer service.Destroy()
	defer service.Shutdown()

	name := slim.NewName(probeNamespace, probeGroup, probeAgent)
	defer name.Destroy()
	app, err := service.CreateAppWithSecret(name, probeSecret)
	if err != nil {
		return fmt.Errorf("create bridge app: %w", err)
	}
	defer app.Destroy()
	connection, err := service.Connect(slim.NewInsecureClientConfig(endpoint))
	if err != nil {
		return fmt.Errorf("connect SLIM: %w", err)
	}
	defer service.Disconnect(connection)
	if err := app.Subscribe(name, &connection); err != nil {
		return fmt.Errorf("subscribe bridge: %w", err)
	}
	defer app.Unsubscribe(name, &connection)

	recorded := &recorder{}
	server := slim.ServerNewWithConnection(app, name, &connection)
	defer server.Destroy()
	a2aslimrpc.NewHandler(a2asrv.NewHandler(&executor{recorder: recorded})).RegisterWith(server)
	httpServer := &http.Server{Addr: metricsAddress, Handler: captureHandler(recorded)}
	go func() {
		if err := httpServer.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
			log.Printf("capture server: %v", err)
		}
	}()
	return server.Serve()
}

func captureHandler(recorded *recorder) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(writer http.ResponseWriter, _ *http.Request) { writer.WriteHeader(http.StatusOK) })
	mux.HandleFunc("GET /capture", func(writer http.ResponseWriter, _ *http.Request) {
		writer.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(writer).Encode(recorded.get())
	})
	return mux
}
