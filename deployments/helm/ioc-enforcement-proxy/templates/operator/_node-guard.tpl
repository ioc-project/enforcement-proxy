{{/* Copyright (c) 2026 Cisco Systems, Inc. and its affiliates */}}
{{/* SPDX-License-Identifier: Apache-2.0 */}}

{{- define "nodeGuard.requireDrainedLegacy" -}}
{{- range . }}
{{- if and (eq (index (.metadata.labels | default dict) "app.kubernetes.io/component") "ioc-node-guard") (ne (index (.metadata.annotations | default dict) "ioc.cisco.com/node-guard-ownership") "cluster-v1") }}
{{- fail "Drain and retire all legacy node guard DaemonSets and Pods before migrating ownership (see node guard installation documentation)" }}
{{- end }}
{{- end }}
{{- end }}

{{- define "nodeGuard.revision" -}}
{{- list .Release.Namespace .Release.Name .Values.nodeGuard .Values.operator.workloadNamespaces | toJson | sha256sum -}}
{{- end -}}
