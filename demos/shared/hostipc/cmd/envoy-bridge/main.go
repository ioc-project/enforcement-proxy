// envoy-bridge preserves the existing demo's private socket contracts.
// It is transport glue, not an authorization endpoint or business executor.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"flag"
	"io"
	"log"
	"net"
	"net/http"
	"os"
	"strings"
	"syscall"
	"time"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/demos/hostipc"
)

func readFrame(reader io.Reader, maximum uint32, value any) error {
	var length uint32
	if err := binary.Read(reader, binary.BigEndian, &length); err != nil {
		return err
	}
	if length == 0 || length > maximum {
		return errors.New("invalid private frame length")
	}
	raw := make([]byte, length)
	if _, err := io.ReadFull(reader, raw); err != nil {
		return err
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(value); err != nil {
		return err
	}
	if decoder.Decode(new(any)) != io.EOF {
		return errors.New("one JSON frame required")
	}
	return nil
}

func writeFrame(writer io.Writer, value any, maximum int) error {
	raw, err := json.Marshal(value)
	if err != nil {
		return err
	}
	if len(raw) > maximum {
		return errors.New("private frame too large")
	}
	if err := binary.Write(writer, binary.BigEndian, uint32(len(raw))); err != nil {
		return err
	}
	_, err = io.Copy(writer, bytes.NewReader(raw))
	return err
}

type sendFunc func(context.Context, string, string) (string, error)

func handleSender(conn net.Conn, destination string, send sendFunc) {
	handleSenderRoutes(conn, map[string]sendFunc{destination: send})
}

func handleSenderRoutes(conn net.Conn, routes map[string]sendFunc) {
	defer conn.Close()
	_ = conn.SetDeadline(time.Now().Add(180 * time.Second))
	var input struct {
		Destination string           `json:"destination"`
		Body        string           `json:"body"`
		Activity    hostipc.Activity `json:"activity"`
	}
	fail := func(code string) { _ = writeFrame(conn, map[string]string{"error": code}, 65536) }
	if readFrame(conn, 128*1024, &input) != nil {
		fail("invalid_context")
		return
	}
	send, registered := routes[input.Destination]
	if !registered || send == nil {
		fail("invalid_context")
		return
	}
	var envelope struct {
		Metadata struct {
			Observe struct {
				Traceparent string `json:"traceparent"`
			} `json:"observe"`
		} `json:"metadata"`
	}
	if json.Unmarshal([]byte(input.Body), &envelope) != nil {
		fail("invalid_context")
		return
	}
	carrier := envelope.Metadata.Observe.Traceparent
	if hostipc.ValidateHTTPActivity([]byte(input.Body), carrier) != nil {
		fail("invalid_context")
		return
	}
	parts := strings.Split(carrier, "-")
	if parts[1] != input.Activity.TraceID || parts[2] != input.Activity.SpanID {
		fail("invalid_context")
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 175*time.Second)
	defer cancel()
	reply, err := send(ctx, input.Body, carrier)
	if err != nil {
		var failure *hostipc.DispatchError
		code := "transport_error"
		if errors.As(err, &failure) {
			code = failure.Code
		}
		log.Printf("flow component=noa-envoy-sender event=response code=%s trace_id=%s span_id=%s", code, parts[1], parts[2])
		fail(code)
		return
	}
	_ = writeFrame(conn, map[string]string{"response": reply}, 1024*1024)
}

func execute(ctx context.Context, path, body, carrier string) (string, error) {
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", path)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	if deadline, ok := ctx.Deadline(); ok {
		_ = conn.SetDeadline(deadline)
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := writeFrame(conn, map[string]string{"body": body, "traceparent": carrier}, 128*1024); err != nil {
		return "", err
	}
	var result struct {
		Response *string `json:"response"`
		Error    string  `json:"error"`
	}
	if err := readFrame(conn, 65536, &result); err != nil {
		return "", err
	}
	if result.Error != "" || result.Response == nil {
		return "", errors.New("execution failed")
	}
	return *result.Response, nil
}

func receiverHandler(socket string) http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	slots := make(chan struct{}, 16)
	mux.HandleFunc("POST /", func(w http.ResponseWriter, r *http.Request) {
		raw, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 65536))
		carrier := r.Header.Get("traceparent")
		if err != nil || hostipc.ValidateHTTPActivity(raw, carrier) != nil {
			http.Error(w, "invalid held activity", 400)
			return
		}
		select {
		case slots <- struct{}{}:
			defer func() { <-slots }()
		default:
			http.Error(w, "executor overloaded", 503)
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 160*time.Second)
		defer cancel()
		reply, err := execute(ctx, socket, string(raw), carrier)
		if err != nil {
			http.Error(w, "NOA upstream failed", 502)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(map[string]string{"response": reply})
	})
	return mux
}

func listenSender(path string) (net.Listener, error) {
	if info, err := os.Lstat(path); err == nil {
		if info.Mode()&os.ModeSocket == 0 {
			return nil, errors.New("sender path is not a socket")
		}
		conn, err := net.DialTimeout("unix", path, time.Second)
		if err == nil {
			conn.Close()
			return nil, errors.New("sender socket already owned")
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return nil, err
		}
		if err := os.Remove(path); err != nil {
			return nil, err
		}
	} else if !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	listener, err := net.Listen("unix", path)
	if err != nil {
		return nil, err
	}
	if err := os.Chmod(path, 0660); err != nil {
		listener.Close()
		return nil, err
	}
	return listener, nil
}

func main() {
	role := flag.String("role", "sender", "sender, receiver or llm")
	socket := flag.String("socket", "/run/host/send.sock", "private socket")
	health := flag.String("health-url", "", "probe health URL and exit")
	flag.Parse()
	if *health != "" {
		client := http.Client{Timeout: 2 * time.Second}
		response, err := client.Get(*health)
		if err != nil {
			log.Fatal(err)
		}
		defer response.Body.Close()
		if response.StatusCode != 200 {
			log.Fatal("unhealthy")
		}
		return
	}
	address := ":8081"
	if *role == "llm" {
		handler, err := llmHandler(os.Getenv("AI_GATEWAY_BASE_URL"), os.Getenv("AI_GATEWAY_API_KEY"), http.DefaultClient)
		if err != nil {
			log.Fatal(err)
		}
		server := http.Server{Addr: address, Handler: handler, ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 10 * time.Second, WriteTimeout: 160 * time.Second, MaxHeaderBytes: 16 * 1024}
		log.Fatal(server.ListenAndServe())
		return
	}
	if *role == "receiver" {
		server := http.Server{Addr: address, Handler: receiverHandler(*socket), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: 165 * time.Second, WriteTimeout: 170 * time.Second, MaxHeaderBytes: 16 * 1024}
		log.Fatal(server.ListenAndServe())
		return
	}
	if *role != "sender" {
		log.Fatal("unknown bridge role")
	}
	endpoint, credentials := os.Getenv("ENVOY_URL"), os.Getenv("ENVOY_CREDENTIALS")
	endpoints := map[string]string{"noa-schedule-agent": endpoint}
	if raw := os.Getenv("ENVOY_DESTINATIONS"); raw != "" {
		if err := json.Unmarshal([]byte(raw), &endpoints); err != nil {
			log.Fatal("invalid registered Envoy destinations")
		}
	}
	if len(endpoints) == 0 || credentials == "" {
		log.Fatal("Envoy endpoint and workload credentials required")
	}
	routes := map[string]sendFunc{}
	for destination, target := range endpoints {
		if destination == "" || target == "" {
			log.Fatal("empty registered Envoy route")
		}
		routes[destination] = func(ctx context.Context, body, carrier string) (string, error) {
			return hostipc.SendHTTP(ctx, target, credentials, body, carrier)
		}
	}
	listener, err := listenSender(*socket)
	if err != nil {
		log.Fatal(err)
	}
	defer listener.Close()
	mux := http.NewServeMux()
	mux.HandleFunc("GET /healthz", func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(200) })
	go func() {
		server := http.Server{Addr: address, Handler: mux, ReadHeaderTimeout: 5 * time.Second}
		if err := server.ListenAndServe(); err != nil {
			log.Fatal(err)
		}
	}()
	slots := make(chan struct{}, 16)
	for {
		conn, err := listener.Accept()
		if err != nil {
			log.Fatal(err)
		}
		select {
		case slots <- struct{}{}:
			go func() {
				defer func() { <-slots }()
				handleSenderRoutes(conn, routes)
			}()
		default:
			_ = conn.SetDeadline(time.Now().Add(time.Second))
			_ = writeFrame(conn, map[string]string{"error": "transport_error"}, 65536)
			conn.Close()
		}
	}
}
