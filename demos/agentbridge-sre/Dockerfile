# syntax=docker/dockerfile:1.7
FROM golang:1.25-bookworm AS build
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates curl gcc && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY backend/go.mod backend/go.sum backend/go.work.sum ./backend/
WORKDIR /src/backend
ENV GOWORK=off
ENV GOFLAGS=-p=1
COPY --from=cfn_source . /src/ioc-scale-cfn-svc
RUN go mod edit -replace github.com/cisco-eti/ioc-scale-cfn-svc=/src/ioc-scale-cfn-svc && go mod download && go run github.com/agntcy/slim-bindings-go/cmd/slim-bindings-setup
WORKDIR /src
COPY backend ./backend
WORKDIR /src/backend
RUN go mod edit -replace github.com/cisco-eti/ioc-scale-cfn-svc=/src/ioc-scale-cfn-svc && go build -tags demo -trimpath -o /out/ioc-agentbridge ./demos/agentbridge-sre/cmd/ioc-agentbridge

WORKDIR /src/demos/agentbridge-sre/agent
COPY demos/agentbridge-sre/agent/go.mod ./
RUN go mod download
COPY demos/agentbridge-sre/agent ./
RUN go build -trimpath -o /out/ioc-sre-agent .

FROM debian:bookworm-slim AS agentbridge
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ioc-agentbridge /usr/local/bin/ioc-agentbridge
ENTRYPOINT ["/usr/local/bin/ioc-agentbridge"]

FROM debian:bookworm-slim AS sre-agent
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/ioc-sre-agent /usr/local/bin/ioc-sre-agent
ENTRYPOINT ["/usr/local/bin/ioc-sre-agent"]

FROM ioc-slim-shadi-worker-runtime:dev AS sre-agent-shadi-controller
COPY --from=build /out/ioc-sre-agent /usr/local/bin/ioc-sre-agent
ENTRYPOINT ["/usr/local/bin/ioc-sre-agent"]
