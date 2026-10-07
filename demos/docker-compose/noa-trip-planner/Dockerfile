# syntax=docker/dockerfile:1.7
FROM golang:1.25.9-bookworm AS build
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates curl gcc && rm -rf /var/lib/apt/lists/*
ENV GOWORK=off
WORKDIR /src/docker-compose/noa-trip-planner/agent
COPY demos/docker-compose/noa-trip-planner/agent/go.mod demos/docker-compose/noa-trip-planner/agent/go.sum ./
COPY demos/shared/oxp /src/shared/oxp
RUN go mod download && go run github.com/agntcy/slim-bindings-go/cmd/slim-bindings-setup@v1.4.0
COPY demos/docker-compose/noa-trip-planner/agent ./
RUN go test ./... && go build -trimpath -o /out/noa-agent .
FROM debian:bookworm-slim
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/noa-agent /usr/local/bin/noa-agent
USER 65532:65532
ENTRYPOINT ["/usr/local/bin/noa-agent"]
