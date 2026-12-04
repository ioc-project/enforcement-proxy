{{- /*
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{/* Direct Helm renders use expression defaults; the launcher resolves the env first. */}}
{{- define "example.value" -}}
{{- $value := toString . -}}
{{- range $expression := regexFindAll "\\$\\{[A-Za-z_][A-Za-z0-9_]*:-[^{}]*\\}" $value -1 -}}
{{- $fallback := regexReplaceAll "^\\$\\{[A-Za-z_][A-Za-z0-9_]*:-([^{}]*)\\}$" $expression "${1}" -}}
{{- $value = replace $expression $fallback $value -}}
{{- end -}}
{{- if contains "${" $value -}}{{ fail "resolve required environment variables with the example-mas launcher before rendering" }}{{- end -}}
{{- $value -}}
{{- end -}}

{{- define "example.image" -}}
{{- $image := . -}}
{{- if and (kindIs "map" .) (hasKey . "image") -}}{{- $image = .image -}}{{- end -}}
{{- if kindIs "string" $image -}}
{{- include "example.value" (required "an image reference is required" $image) -}}
{{- else -}}
{{- printf "%s:%s" (include "example.value" (required "image.repository is required" $image.repository)) (include "example.value" (default "latest" $image.tag)) -}}
{{- end -}}
{{- end -}}

{{/* Fixed workload configuration is explicit; secret values never enter this map. */}}
{{- define "example.env" -}}
{{- if hasKey .root.Values.environment .name -}}
{{- index .root.Values.environment .name | toString -}}
{{- else -}}{{ .default }}{{- end -}}
{{- end -}}

{{- define "example.configs" -}}
{{- $config := dict -}}
{{- range $name := list "init.sql" "collector.json" "example.conf" "config.json" "event-rules.yaml" -}}
{{- $_ := set $config $name ($.Files.Get (printf "files/%s" $name)) -}}
{{- end -}}
{{- mergeOverwrite $config (.Values.configs | default dict) | toYaml -}}
{{- end -}}

{{- define "example.platformConfigs" -}}
{{- $config := dict -}}
{{- range $name := list "clickhouse-rabbitmq-config.xml" "init-scope-clickhouse.sql" "init-scope-clickhouse.sh" "init-scope-rabbitmq.sh" "init-postgres.sh" "wait-clickhouse.sh" -}}
{{- $_ := set $config $name ($.Files.Get (printf "files/%s" $name)) -}}
{{- end -}}
{{- mergeOverwrite $config (.Values.platform.configs | default dict) | toYaml -}}
{{- end -}}

{{/* Keep the launcher's CE log settings scoped to the CE. Native Helm overrides
     remain explicit through environment, as for the other fixed workloads. */}}
{{- define "example.ceEnv" -}}
{{- $settings := mergeOverwrite (deepCopy .root.Values.ceEnvironment) .root.Values.environment -}}
{{- if hasKey $settings .name -}}
{{- index $settings .name | toString -}}
{{- else -}}{{ .default }}{{- end -}}
{{- end -}}

{{/* Physical names follow Compose; Service DNS and Pod labels retain logical roles. */}}
{{- define "example.deployment" -}}
{{- $suffixes := dict "coordinator" "coordinator" "worker" "worker" "mcp" "mcp" "event-exporter" "event-exporter" -}}
{{- $prefix := .root.Values.deploymentPrefix -}}
{{- if or (gt (len $prefix) 27) (not (regexMatch "^[a-z0-9]([a-z0-9-]*[a-z0-9])?$" $prefix)) -}}{{ fail "deploymentPrefix must be a lowercase DNS label of 1 to 27 characters" }}{{- end -}}
{{- $platform := dict "rabbitmq" "rabbitmq" "ioc-analytics-api" "scope-api" "redis" "redis" "neo4j" "neo4j" "clickhouse-server" "clickhouse" "otel-collector" "otel-collector" "norm" "norm" "ioc-scale-db" "db" "ioc-scale-cfn-svc" "cfn-svc" "ioc-scale-cf-mgmt-svc" "cf-mgmt-svc" "ioc-scale-cf-mgmt-plane-ui" "cf-mgmt-plane-ui" "ioc-scale-cf-demo-ce" "cf-demo-ce" -}}
{{- if eq .name "ioc-analytics-api" -}}ioc-scope-api{{- else if hasKey $platform .name -}}{{ printf "ioc-%s" (index $platform .name) }}{{- else if hasKey $suffixes .name -}}{{ printf "%s-%s" $prefix (index $suffixes .name) }}{{- else -}}{{ .name }}{{- end -}}
{{- end -}}

{{- define "example.service" -}}
{{- include "example.deployment" (dict "root" (dict "Values" (dict "deploymentPrefix" "ioc-example-mas")) "name" .) -}}
{{- end -}}
