// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package openshell

import (
	"errors"
	"fmt"
	"os"
	"regexp"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

var environmentKey = regexp.MustCompile(`^[A-Za-z_][A-Za-z0-9_]*$`)

// Only synthetic keys enter the administrative CLI environment. --env-from
// maps them back to the original sandbox keys without altering CLI trust/PATH.
func ApplicationEnvironment(directory string, values map[string]string) (string, []string, error) {
	aliases := map[string]string{}
	bindings := make([]string, 0, len(values))
	for i, key := range contract.SortedNames(values) {
		if !environmentKey.MatchString(key) {
			return "", nil, errors.New("unsupported OpenShell environment key")
		}
		alias := fmt.Sprintf("IOC_OPENSHELL_APP_ENV_%d", i)
		aliases[alias] = values[key]
		bindings = append(bindings, key+"="+alias)
	}
	path, err := environmentFile(directory, aliases)
	return path, bindings, err
}

func environmentFile(directory string, values map[string]string) (string, error) {
	f, err := os.CreateTemp(directory, ".environment-")
	if err != nil {
		return "", err
	}
	success := false
	defer func() {
		f.Close()
		if !success {
			os.Remove(f.Name())
		}
	}()
	for _, key := range contract.SortedNames(values) {
		if !environmentKey.MatchString(key) || strings.ContainsAny(values[key], "\x00\r\n") || len(values[key]) > 8192 {
			return "", errors.New("unsupported OpenShell environment")
		}
		if _, err := fmt.Fprintln(f, key+"="+values[key]); err != nil {
			return "", err
		}
	}
	if err := f.Close(); err != nil {
		return "", err
	}
	success = true
	return f.Name(), nil
}
