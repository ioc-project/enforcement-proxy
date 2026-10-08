package hostipc

import (
	"bytes"
	"context"
	"crypto/tls"
	"crypto/x509"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// ValidateHTTPActivity binds the exact held message to its published carrier.
func ValidateHTTPActivity(body []byte, carrier string) error {
	parts := strings.Split(carrier, "-")
	if len(body) > 65536 || len(parts) != 4 || parts[0] != "00" || !validHex(parts[1], 32) || !validHex(parts[2], 16) || len(parts[3]) != 2 {
		return errors.New("invalid published activity")
	}
	if _, err := hex.DecodeString(parts[3]); err != nil || parts[3] != strings.ToLower(parts[3]) {
		return errors.New("invalid published activity flags")
	}
	var envelope struct {
		Metadata struct {
			Observe struct {
				Traceparent string `json:"traceparent"`
			} `json:"observe"`
		} `json:"metadata"`
	}
	if err := json.Unmarshal(body, &envelope); err != nil {
		return err
	}
	if envelope.Metadata.Observe.Traceparent != carrier {
		return errors.New("held activity differs from carrier")
	}
	return nil
}

// SendHTTP selects only the configured Envoy endpoint: there is no direct-peer
// fallback. Identity is certificate-bound; callers do not submit a verdict.
func SendHTTP(ctx context.Context, endpoint, credentials, body, carrier string) (string, error) {
	if err := ValidateHTTPActivity([]byte(body), carrier); err != nil {
		return "", err
	}
	target, err := url.Parse(endpoint)
	if err != nil || target.Scheme != "https" || target.Host == "" || target.User != nil {
		return "", errors.New("verified HTTPS Envoy endpoint required")
	}
	caPEM, err := os.ReadFile(filepath.Join(credentials, "ca.crt"))
	if err != nil {
		return "", err
	}
	ca := x509.NewCertPool()
	if !ca.AppendCertsFromPEM(caPEM) {
		return "", errors.New("invalid Envoy CA")
	}
	certificate, err := tls.LoadX509KeyPair(filepath.Join(credentials, "client.crt"), filepath.Join(credentials, "client.key"))
	if err != nil {
		return "", err
	}
	transport := http.DefaultTransport.(*http.Transport).Clone()
	transport.Proxy = nil
	transport.TLSClientConfig = &tls.Config{RootCAs: ca, Certificates: []tls.Certificate{certificate}, MinVersion: tls.VersionTLS12}
	defer transport.CloseIdleConnections()
	client := &http.Client{Transport: transport, Timeout: 180 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, strings.NewReader(body))
	if err != nil {
		return "", err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("traceparent", carrier)
	response, err := client.Do(request)
	if err != nil {
		return "", err
	}
	defer response.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(response.Body, 1024*1024+1))
	if err != nil {
		return "", err
	}
	if len(raw) > 1024*1024 {
		return "", &DispatchError{Code: "transport_error"}
	}
	if response.StatusCode != http.StatusOK {
		if response.StatusCode == http.StatusBadGateway && bytes.Equal(bytes.TrimSpace(raw), []byte("NOA upstream failed")) {
			return "", &DispatchError{Code: "upstream_error"}
		}
		if response.StatusCode == 403 && bytes.Equal(bytes.TrimSpace(raw), []byte("blocked by enforcement")) {
			return "", &DispatchError{Code: "blocked"}
		}
		return "", &DispatchError{Code: "authorization_unavailable"}
	}
	var result struct {
		Response *string `json:"response"`
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(&result); err != nil {
		return "", &DispatchError{Code: "transport_error"}
	}
	if decoder.Decode(new(any)) != io.EOF || result.Response == nil {
		return "", &DispatchError{Code: "transport_error"}
	}
	return *result.Response, nil
}
