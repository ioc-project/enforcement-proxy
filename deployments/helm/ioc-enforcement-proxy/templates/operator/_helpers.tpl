{{- define "operator.name" -}}
{{- printf "%s-ioc-operator" .Release.Name | trunc 50 | trimSuffix "-" -}}
{{- end -}}
{{- define "operator.labels" -}}
app.kubernetes.io/name: ioc-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}
