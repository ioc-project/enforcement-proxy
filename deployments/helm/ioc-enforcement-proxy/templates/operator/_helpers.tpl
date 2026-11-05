{{- define "operator.name" -}}
{{- include "ep.component" (dict "root" . "name" "operator" "prefixLimit" 39) -}}
{{- end -}}
{{- define "operator.labels" -}}
app.kubernetes.io/name: ioc-operator
app.kubernetes.io/instance: {{ .Release.Name }}
app.kubernetes.io/managed-by: {{ .Release.Service }}
{{- end -}}
