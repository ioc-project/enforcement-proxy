{{- /*
Copyright (c) 2026 Cisco Systems, Inc. and its affiliates
SPDX-License-Identifier: Apache-2.0
*/ -}}

{{- define "platform.initTemplate" -}}
{{- $root := .root -}}
{{- $kind := .kind -}}
metadata:
  labels:
    app: {{ $kind }}-init
    app.kubernetes.io/part-of: ioc-platform
    app.kubernetes.io/instance: {{ $root.Release.Name | quote }}
  annotations:
    checksum/credentials: {{ $root.Values.credentialsDigest | quote }}
    sidecar.istio.io/inject: "false"
spec:
  automountServiceAccountToken: false
  enableServiceLinks: false
  restartPolicy: OnFailure
  containers:
    - name: app
      image: {{ include "platform.image" (index $root.Values.images $kind) | quote }}
      imagePullPolicy: IfNotPresent
      command:
        - /bin/sh
        - {{ if eq $kind "postgres" }}/scripts/init-postgres.sh{{ else }}/scripts/init-scope-{{ $kind }}.sh{{ end }}
      env:
        {{- if eq $kind "postgres" }}
        - name: PGHOST
          value: ioc-scale-db
        - name: PGUSER
          valueFrom:
            secretKeyRef: {name: {{ $root.Values.credentialsSecret }}, key: db-user}
        - name: PGPASSWORD
          valueFrom:
            secretKeyRef: {name: {{ $root.Values.credentialsSecret }}, key: db-password}
        {{- else if eq $kind "clickhouse" }}
        - name: CLICKHOUSE_HOST
          value: clickhouse-server
        - name: CLICKHOUSE_PORT
          value: "8123"
        - name: CLICKHOUSE_NATIVE_PORT
          value: "9000"
        - name: SCOPE_INIT_DELAY_SECONDS
          value: "5"
        - name: CLICKHOUSE_USERNAME
          valueFrom:
            secretKeyRef: {name: {{ $root.Values.credentialsSecret }}, key: ch-user}
        - name: CLICKHOUSE_PASSWORD
          valueFrom:
            secretKeyRef: {name: {{ $root.Values.credentialsSecret }}, key: ch-password}
        {{- else }}
        - name: RABBITMQ_HOST
          value: rabbitmq
        - name: RABBITMQ_PORT
          value: "5672"
        - name: RABBITMQ_MANAGEMENT_PORT
          value: "15672"
        - name: RABBITMQ_USER
          valueFrom:
            secretKeyRef: {name: {{ $root.Values.credentialsSecret }}, key: rabbitmq-user}
        - name: RABBITMQ_PASSWORD
          valueFrom:
            secretKeyRef: {name: {{ $root.Values.credentialsSecret }}, key: rabbitmq-password}
        {{- end }}
      resources:
        requests: {cpu: 25m, memory: 64Mi}
        limits: {cpu: "1", memory: 1Gi}
      volumeMounts:
        - {name: platform-configs, mountPath: /scripts, readOnly: true}
  volumes:
    - name: platform-configs
      configMap: {name: platform-scripts}
{{- end -}}
