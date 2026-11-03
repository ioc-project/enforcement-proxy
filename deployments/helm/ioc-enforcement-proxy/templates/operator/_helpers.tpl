{{- define "operator.name" -}}
{{- printf "%s-adapter-controller" (include "ep.fullname" . | trunc 29 | trimSuffix "-") -}}
{{- end -}}
{{- define "operator.labels" -}}
app.kubernetes.io/name: ioc-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}
