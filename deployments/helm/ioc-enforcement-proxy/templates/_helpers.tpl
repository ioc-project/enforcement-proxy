{{- /*
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{- define "ep.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 40 | trimSuffix "-" -}}
{{- end -}}
{{- define "ep.fullname" -}}
{{- default (printf "%s-%s" .Release.Name (include "ep.name" .)) .Values.fullnameOverride | trunc 48 | trimSuffix "-" -}}
{{- end -}}
{{/* Scoped Compose component names; persistent installation references remain stable. */}}
{{- define "ep.component" -}}
{{- $prefix := default "ioc-enforcement-proxy" .root.Values.fullnameOverride -}}
{{- $suffix := .name -}}
{{- if eq .name "frontend" -}}{{- $suffix = "explorer-ui" -}}{{- end -}}
{{- printf "%s-%s" ($prefix | trunc (int (default 48 .prefixLimit)) | trimSuffix "-") $suffix -}}
{{- end -}}
{{- define "ep.selector" -}}
app.kubernetes.io/name: {{ include "ep.name" . }}
app.kubernetes.io/instance: {{ .Release.Name }}
{{- end -}}
{{- define "ep.labels" -}}
{{ include "ep.selector" . }}
helm.sh/chart: {{ printf "%s-%s" .Chart.Name .Chart.Version }}
app.kubernetes.io/version: {{ .Chart.AppVersion | quote }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}
{{- define "ep.image" -}}{{ .repository }}:{{ .tag }}{{- end -}}
{{- define "ep.dbSecret" -}}{{ default (printf "%s-database" (include "ep.fullname" .)) .Values.postgres.existingSecret }}{{- end -}}
{{- define "ep.clientSecret" -}}{{ default (printf "%s-journal-client" (include "ep.fullname" .)) .Values.journal.clientSecret }}{{- end -}}
{{- define "ep.serverSecret" -}}{{ default (printf "%s-journal-server" (include "ep.fullname" .)) .Values.journal.serverSecret }}{{- end -}}

{{- define "ep.validateAdapter" -}}
{{- if and (not .Values.postgres.enabled) (has .Values.mediationCore.auditPersistenceMode (list "AUDIT_PERSISTENCE_MODE_INTERNAL" "AUDIT_PERSISTENCE_MODE_INTERNAL_AND_CFN")) -}}
{{- fail "internal audit persistence requires postgres.enabled=true" -}}
{{- end -}}
{{- end -}}
