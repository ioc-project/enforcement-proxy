{{- /*
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{- define "operator.name" -}}
{{- include "ep.component" (dict "root" . "name" "operator" "prefixLimit" 39) -}}
{{- end -}}
{{- define "operator.labels" -}}
app.kubernetes.io/name: ioc-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}
