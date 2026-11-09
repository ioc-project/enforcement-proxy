// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package reconciler

import (
	"context"
	"errors"
	"reflect"
	"strings"
	"testing"
)

func TestOpenShellImageEnvironment(t *testing.T) {
	for _, test := range []struct {
		name, raw string
		failure   error
		want      map[string]string
	}{
		{name: "defaults", raw: `["IMAGE_PORT=8080","EMPTY=","SECRET=literal$$image=value"]`, want: map[string]string{"IMAGE_PORT": "8080", "EMPTY": "", "SECRET": "literal$$image=value"}},
		{name: "none", raw: `null`, want: map[string]string{}},
		{name: "runtime defaults", raw: `["HOME=/image","USER=root","SHELL=/image/shell","TERM=image","OPENSHELL_SANDBOX_TOKEN=secret","PATH=/image/bin"]`, want: map[string]string{"PATH": "/image/bin"}},
		{name: "invalid json", raw: `{`},
		{name: "invalid entry", raw: `["secret-without-key"]`},
		{name: "empty key", raw: `["=secret"]`},
		{name: "inspect failure", failure: errors.New("image unavailable")},
	} {
		t.Run(test.name, func(t *testing.T) {
			d := &DockerRuntime{}
			d.run = func(_ context.Context, command dockerRuntimeCommand) ([]byte, error) {
				if strings.Join(command.Args, " ") != "image inspect --format {{json .Config.Env}} sha256:pinned" {
					t.Fatal("unexpected image environment command")
				}
				return []byte(test.raw), test.failure
			}
			got, err := d.openShellImageEnvironment(context.Background(), "sha256:pinned")
			if test.want == nil {
				if err == nil || strings.Contains(err.Error(), "secret") {
					t.Fatal("invalid metadata must fail without exposing values")
				}
			} else if err != nil || !reflect.DeepEqual(got, test.want) {
				t.Fatalf("image defaults changed: %v", err)
			}
		})
	}
}
