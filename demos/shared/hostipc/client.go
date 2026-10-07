// Package hostipc is a demo-owned client of a trusted host's private Unix socket.
// It carries a previously published activity reference, not a policy verdict.
package hostipc

import (
	"bytes"
	"context"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"strings"
	"time"
)

type Activity struct {
	TraceID string `json:"trace_id"`
	SpanID  string `json:"span_id"`
}

type DispatchError struct{ Code string }

func (e *DispatchError) Error() string { return e.Code }

func Send(ctx context.Context, socket, destination, body, traceparent string) (string, error) {
	parts := strings.Split(traceparent, "-")
	if len(parts) != 4 || parts[0] != "00" || !validHex(parts[1], 32) || !validHex(parts[2], 16) || len(parts[3]) != 2 {
		return "", errors.New("missing published activity")
	}
	data, err := json.Marshal(struct {
		Destination string   `json:"destination"`
		Body        string   `json:"body"`
		Activity    Activity `json:"activity"`
	}{destination, body, Activity{parts[1], parts[2]}})
	if err != nil {
		return "", err
	}
	if len(data) > 128*1024 {
		return "", errors.New("host request too large")
	}
	var dialer net.Dialer
	conn, err := dialer.DialContext(ctx, "unix", socket)
	if err != nil {
		return "", err
	}
	defer conn.Close()
	deadline := time.Now().Add(180 * time.Second)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	if err := conn.SetDeadline(deadline); err != nil {
		return "", err
	}
	stop := context.AfterFunc(ctx, func() { _ = conn.Close() })
	defer stop()
	if err := binary.Write(conn, binary.BigEndian, uint32(len(data))); err != nil {
		return "", err
	}
	if _, err := io.Copy(conn, strings.NewReader(string(data))); err != nil {
		return "", err
	}
	var length uint32
	if err := binary.Read(conn, binary.BigEndian, &length); err != nil {
		return "", err
	}
	if length == 0 || length > 1024*1024 {
		return "", errors.New("invalid host response length")
	}
	response := make([]byte, length)
	if _, err := io.ReadFull(conn, response); err != nil {
		return "", err
	}
	var result struct {
		Response *string `json:"response"`
		Error    string  `json:"error"`
	}
	decoder := json.NewDecoder(bytes.NewReader(response))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return "", err
	}
	if err := decoder.Decode(new(any)); err != io.EOF {
		return "", errors.New("trailing host response data")
	}
	if result.Error != "" {
		return "", &DispatchError{Code: result.Error}
	}
	if result.Response == nil {
		return "", errors.New("missing host response")
	}
	if strings.HasPrefix(*result.Response, "agent error:") {
		return "", &DispatchError{Code: "execution_error"}
	}
	return *result.Response, nil
}

func validHex(value string, length int) bool {
	decoded, err := hex.DecodeString(value)
	return err == nil && len(value) == length && value == strings.ToLower(value) && !bytes.Equal(decoded, make([]byte, length/2))
}

type metadataKey struct{}

func WithMetadata(ctx context.Context, metadata map[string]string) context.Context {
	copy := make(map[string]string, len(metadata))
	for k, v := range metadata {
		copy[k] = v
	}
	return context.WithValue(ctx, metadataKey{}, copy)
}

func MetadataFromContext(ctx context.Context) (map[string]string, bool) {
	value, ok := ctx.Value(metadataKey{}).(map[string]string)
	return value, ok
}
