# syntax=docker/dockerfile:1.7
FROM golang:1.25-bookworm AS build
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates curl gcc && rm -rf /var/lib/apt/lists/*
ENV GOWORK=off
WORKDIR /src/docker-compose/agentbridge-sre/agent
COPY demos/docker-compose/agentbridge-sre/agent/go.mod demos/docker-compose/agentbridge-sre/agent/go.sum ./
COPY demos/shared/oxp /src/shared/oxp
RUN go mod download && go run github.com/agntcy/slim-bindings-go/cmd/slim-bindings-setup@v1.4.0
COPY demos/docker-compose/agentbridge-sre/agent ./
RUN go build -trimpath -o /out/ioc-sre-agent .

FROM debian:bookworm-slim AS sre-agent
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ioc-sre-agent /usr/local/bin/ioc-sre-agent
ENTRYPOINT ["/usr/local/bin/ioc-sre-agent"]

FROM ioc-slim-shadi-worker-runtime:dev AS sre-agent-shadi-controller
COPY --from=build /out/ioc-sre-agent /usr/local/bin/ioc-sre-agent
ENTRYPOINT ["/usr/local/bin/ioc-sre-agent"]
