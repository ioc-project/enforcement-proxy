{{- define "ep.name" -}}
{{- default .Chart.Name .Values.nameOverride | trunc 40 | trimSuffix "-" -}}
{{- end -}}
{{- define "ep.fullname" -}}
{{- default (printf "%s-%s" .Release.Name (include "ep.name" .)) .Values.fullnameOverride | trunc 48 | trimSuffix "-" -}}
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
{{- if not (has .Values.adapter (list "envoy" "shadi")) -}}
{{- fail "adapter must be envoy or shadi" -}}
{{- end -}}
{{- if eq .Values.adapter "shadi" -}}
{{- if .Values.application -}}{{- fail "application composition is only supported with adapter=envoy" -}}{{- end -}}
{{- if ne .Values.proxy.failurePosture "fail_closed" -}}{{- fail "SHADi requires proxy.failurePosture=fail_closed" -}}{{- end -}}
{{- $timeout := toString .Values.proxy.cfTimeout -}}
{{- if not (regexMatch "^([0-9]+([.][0-9]+)?)(ms|s)$" $timeout) -}}
{{- fail "SHADi proxy.cfTimeout must be a positive duration in s or ms below 4s" -}}
{{- end -}}
{{- $seconds := float64 (trimSuffix "s" $timeout) -}}
{{- if hasSuffix "ms" $timeout -}}{{- $seconds = divf (float64 (trimSuffix "ms" $timeout)) 1000 -}}{{- end -}}
{{- if or (le $seconds 0.0) (ge $seconds 4.0) -}}{{- fail "SHADi proxy.cfTimeout must be positive and below 4s" -}}{{- end -}}
{{- $config := mustFromJson (required "shadi.config is required" .Values.shadi.config) -}}
{{- if not (kindIs "map" $config) -}}{{- fail "shadi.config must be a JSON object" -}}{{- end -}}
{{- if or (not (kindIs "slice" $config.hosts)) (not (kindIs "slice" $config.routes)) -}}
{{- fail "shadi.config requires hosts and routes arrays" -}}
{{- end -}}
{{- if or (eq (len $config.hosts) 0) (eq (len $config.routes) 0) -}}
{{- fail "shadi.config requires non-empty hosts and routes arrays" -}}
{{- end -}}
{{- if not .Values.shadi.tlsSecret -}}{{- fail "shadi.tlsSecret is required" -}}{{- end -}}
{{- if not .Values.proxy.cfAddress -}}{{- fail "proxy.cfAddress is required" -}}{{- end -}}
{{- end -}}
{{- end -}}

{{/* Non-secret settings shared by the Envoy sidecar and the SHADi verifier. Credentials stay in Secrets. */}}
{{- define "ep.enforcementEnv" -}}
CF_ENFORCEMENT_ADDRESS: {{ required "proxy.cfAddress is required" .Values.proxy.cfAddress | quote }}
CF_ENFORCEMENT_ALLOW_PLAINTEXT: {{ .Values.proxy.cfAllowPlaintext | default false | quote }}
CF_ENFORCEMENT_TIMEOUT: {{ .Values.proxy.cfTimeout | quote }}
MAX_MEDIATED_BODY_BYTES: {{ .Values.proxy.maxBodyBytes | quote }}
AUDIT_CAPTURE_MAX_BYTES: {{ .Values.proxy.captureMaxBytes | quote }}
AUDIT_REDACT_PATTERNS: {{ .Values.proxy.redactPatterns | quote }}
AUDIT_JOURNAL_ADDRESS: {{ printf "%s-mediation-core:8081" (include "ep.fullname" .) | quote }}
AUDIT_JOURNAL_QUEUE_CAPACITY: {{ .Values.journal.queueCapacity | quote }}
AUDIT_JOURNAL_RPC_TIMEOUT: {{ .Values.journal.rpcTimeout | quote }}
AUDIT_JOURNAL_TLS_CA_FILE: /run/journal/ca.crt
AUDIT_JOURNAL_TLS_CERT_FILE: /run/journal/tls.crt
AUDIT_JOURNAL_TLS_KEY_FILE: /run/journal/tls.key
AUDIT_JOURNAL_TLS_SERVER_NAME: {{ .Values.journal.serverName | quote }}
{{- end -}}
