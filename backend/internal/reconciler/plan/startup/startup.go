// Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
// SPDX-License-Identifier: Apache-2.0

package startup

import (
	"errors"
	"strings"

	"github.com/cisco-eti/ioc-scaling-enforcement-proxy/backend/internal/reconciler/internal/contract"
)

type Fence struct {
	Service, Epoch, Generation, ScriptPath, ControlDirectory string
	Argv                                                     []string
}

func Word(value string) string { return "'" + strings.ReplaceAll(value, "'", "'\\''") + "'" }

func Script(fence Fence) ([]byte, error) {
	if !contract.ServiceName(fence.Service) || !contract.Component(fence.Epoch) || !contract.Component(fence.Generation) || len(fence.Argv) == 0 {
		return nil, errors.New("startup fence lacks its scoped generation")
	}
	argv := make([]string, len(fence.Argv))
	for i, argument := range fence.Argv {
		if strings.ContainsRune(argument, 0) {
			return nil, errors.New("invalid startup argument")
		}
		argv[i] = Word(argument)
	}
	script := `#!/bin/sh
set -fu
IFS= read -r physical_hostname < /etc/hostname
IFS= read -r process_stat < /proc/1/stat
process_fields=${process_stat##*) }
set -- $process_fields
shift 19
physical_ticks=$1
physical_namespace=$(/bin/readlink /proc/1/ns/pid) || exit 70
case "$physical_namespace" in pid:\[*\]) ;; *) exit 70;; esac
IFS= read -r physical_nonce < /proc/sys/kernel/random/uuid || exit 70
case "$physical_nonce" in ????????-????-????-????-????????????) ;; *) exit 70;; esac
case "$physical_nonce" in *[!0-9a-f-]*) exit 70;; esac
# A fresh process nonce outlives exec but never a container restart. Keep the
# authoritative copy in this shell, so the application cannot rewrite it while
# waiting for the controller's protected readiness grant.
(umask 077; set -C; printf '%s\n' "$physical_nonce" > /ioc-startup/process/nonce) || exit 70
case "$physical_ticks" in ''|*[!0-9]*) exit 70;; esac
while :; do
 if [ -f /etc/ioc/startup/ready ]; then
  token_epoch= token_generation= token_hostname= token_ticks= token_id= token_namespace= token_nonce= token_extra=
  if IFS=' ' read -r token_epoch token_generation token_hostname token_ticks token_id token_namespace token_nonce token_extra < /etc/ioc/startup/ready; then
   case "$token_id" in ''|*[!0-9a-f]*) token_id=;; esac
   if [ "$token_epoch" = ` + Word(fence.Epoch) + ` ] && [ "$token_generation" = ` + Word(fence.Generation) + ` ] && [ "$token_hostname" = "$physical_hostname" ] && [ "$token_ticks" = "$physical_ticks" ] && [ "${#token_id}" -eq 64 ] && [ "$token_namespace" = "$physical_namespace" ] && [ "$token_nonce" = "$physical_nonce" ] && [ -z "$token_extra" ]; then
    break
   fi
  fi
 fi
 /bin/sleep 1
done
exec ` + strings.Join(argv, " ") + "\n"
	return []byte(script), nil
}
