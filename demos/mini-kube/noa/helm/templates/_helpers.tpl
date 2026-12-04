{{- /*
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{/* Direct Helm renders use expression defaults; the launcher resolves the env first. */}}
{{- define "noa.value" -}}
{{- $value := toString . -}}
{{- range $expression := regexFindAll "\\$\\{[A-Za-z_][A-Za-z0-9_]*:-[^{}]*\\}" $value -1 -}}
{{- $fallback := regexReplaceAll "^\\$\\{[A-Za-z_][A-Za-z0-9_]*:-([^{}]*)\\}$" $expression "${1}" -}}
{{- $value = replace $expression $fallback $value -}}
{{- end -}}
{{- if contains "${" $value -}}{{ fail "resolve required environment variables with the NOA launcher before rendering" }}{{- end -}}
{{- $value -}}
{{- end -}}

{{- define "noa.image" -}}
{{- $image := . -}}
{{- if and (kindIs "map" .) (hasKey . "image") -}}{{- $image = .image -}}{{- end -}}
{{- if kindIs "string" $image -}}
{{- include "noa.value" (required "an image reference is required" $image) -}}
{{- else -}}
{{- printf "%s:%s" (include "noa.value" (required "image.repository is required" $image.repository)) (include "noa.value" (default "latest" $image.tag)) -}}
{{- end -}}
{{- end -}}

{{/* Fixed workload configuration is explicit; secret values never enter this map. */}}
{{- define "noa.env" -}}
{{- if hasKey .root.Values.environment .name -}}
{{- index .root.Values.environment .name | toString -}}
{{- else -}}{{ .default }}{{- end -}}
{{- end -}}

{{- define "noa.configs" -}}
{{- $config := dict -}}
{{- range $name := list "init.sql" "collector.json" "noa.conf" "config.json" "event-rules.yaml" -}}
{{- $_ := set $config $name ($.Files.Get (printf "files/%s" $name)) -}}
{{- end -}}
{{- mergeOverwrite $config (.Values.configs | default dict) | toYaml -}}
{{- end -}}

{{- define "noa.platformConfigs" -}}
{{- $config := dict -}}
{{- range $name := list "clickhouse-rabbitmq-config.xml" "init-scope-clickhouse.sql" "init-scope-clickhouse.sh" "init-scope-rabbitmq.sh" "init-postgres.sh" "wait-clickhouse.sh" -}}
{{- $_ := set $config $name ($.Files.Get (printf "files/%s" $name)) -}}
{{- end -}}
{{- mergeOverwrite $config (.Values.platform.configs | default dict) | toYaml -}}
{{- end -}}

{{/* Keep the launcher's CE log settings scoped to the CE. Native Helm overrides
     remain explicit through environment, as for the other fixed workloads. */}}
{{- define "noa.ceEnv" -}}
{{- $settings := mergeOverwrite (deepCopy .root.Values.ceEnvironment) .root.Values.environment -}}
{{- if hasKey $settings .name -}}
{{- index $settings .name | toString -}}
{{- else -}}{{ .default }}{{- end -}}
{{- end -}}

{{/* Deployment and Service names are distinct from the stable Pod selector labels. */}}
{{- define "noa.deployment" -}}
{{- $suffixes := dict "noa" "api" "noa-moderator" "moderator" "noa-schedule-agent" "schedule-agent" "noa-itinerary-agent" "itinerary-agent" "noa-concierge-agent" "concierge-agent" "noa-mcp" "mcp" "noa-ui" "ui" "event-exporter" "event-exporter" -}}
{{- $prefix := .root.Values.deploymentPrefix -}}
{{- if or (gt (len $prefix) 27) (not (regexMatch "^[a-z0-9]([a-z0-9-]*[a-z0-9])?$" $prefix)) -}}{{ fail "deploymentPrefix must be a lowercase DNS label of 1 to 27 characters" }}{{- end -}}
{{- $platform := dict "rabbitmq" "rabbitmq" "ioc-analytics-api" "scope-api" "redis" "redis" "neo4j" "neo4j" "clickhouse-server" "clickhouse" "otel-collector" "otel-collector" "norm" "norm" "ioc-scale-db" "db" "ioc-scale-cfn-svc" "cfn-svc" "ioc-scale-cf-mgmt-svc" "cf-mgmt-svc" "ioc-scale-cf-mgmt-plane-ui" "cf-mgmt-plane-ui" "ioc-scale-cf-demo-ce" "cf-demo-ce" "demo-registry" "demo-registry" -}}
{{- if hasKey $platform .name -}}{{ printf "ioc-%s" (index $platform .name) }}{{- else if hasKey $suffixes .name -}}{{ printf "%s-%s" $prefix (index $suffixes .name) }}{{- else -}}{{ .name }}{{- end -}}
{{- end -}}

{{- define "noa.service" -}}
{{- include "noa.deployment" (dict "root" (dict "Values" (dict "deploymentPrefix" "ioc-noa")) "name" .) -}}
{{- end -}}
