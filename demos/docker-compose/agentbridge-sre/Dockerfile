# syntax=docker/dockerfile:1.7
FROM golang:1.25-bookworm AS build
ENV GOWORK=off
WORKDIR /src/shadi/agentbridge-sre/agent
COPY demos/docker-compose/agentbridge-sre/agent/go.mod demos/docker-compose/agentbridge-sre/agent/go.sum ./
COPY demos/shared/oxp /src/shared/oxp
COPY demos/shared/hostipc /src/shared/hostipc
RUN go mod download
COPY demos/docker-compose/agentbridge-sre/agent ./
RUN CGO_ENABLED=0 go build -trimpath -o /out/ioc-sre-agent .

FROM debian:bookworm-slim AS sre-agent
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ioc-sre-agent /usr/local/bin/ioc-sre-agent
ENTRYPOINT ["/usr/local/bin/ioc-sre-agent"]

FROM ioc-demo-shadi-host:dev AS sre-agent-shadi-controller
COPY --from=build /out/ioc-sre-agent /usr/local/bin/ioc-sre-agent
ENTRYPOINT ["/usr/local/bin/ioc-sre-agent"]
