{{- /*
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
*/ -}}
{{- define "platform.image" -}}
{{- if and (kindIs "map" .) (hasKey . "image") -}}{{ .image }}{{- else -}}{{ . }}{{- end -}}
{{- end -}}
{{- define "platform.env" -}}
{{- if hasKey .root.Values.environment .name -}}{{ index .root.Values.environment .name | toString }}{{- else -}}{{ .default }}{{- end -}}
{{- end -}}
{{- define "platform.deployment" -}}{{ .name }}{{- end -}}
{{- define "platform.configs" -}}
{{- $config := dict -}}
{{- range $name := list "init.sql" "collector.json" -}}
{{- $_ := set $config $name ($.Files.Get (printf "files/%s" $name)) -}}
{{- end -}}
{{- $config | toYaml -}}
{{- end -}}
{{- define "platform.platformConfigs" -}}
{{- $config := dict -}}
{{- range $name := list "event-rules.yaml" "clickhouse-rabbitmq-config.xml" "init-scope-clickhouse.sql" "init-scope-clickhouse.sh" "init-scope-rabbitmq.sh" "init-postgres.sh" "wait-clickhouse.sh" -}}
{{- $_ := set $config $name ($.Files.Get (printf "files/%s" $name)) -}}
{{- end -}}
{{- mergeOverwrite $config (.Values.platform.configs | default dict) | toYaml -}}
{{- end -}}
