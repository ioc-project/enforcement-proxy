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
