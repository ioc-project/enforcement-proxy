FROM golang:1.25-bookworm AS build
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates curl gcc && rm -rf /var/lib/apt/lists/*
ENV GOFLAGS=-p=1
WORKDIR /src/docker-compose/financial-assistant/adapter
COPY demos/docker-compose/financial-assistant/adapter/go.mod demos/docker-compose/financial-assistant/adapter/go.sum ./
COPY demos/shared/oxp /src/shared/oxp
RUN go mod download && go run github.com/agntcy/slim-bindings-go/cmd/slim-bindings-setup
COPY demos/docker-compose/financial-assistant/adapter .
RUN go build -trimpath -o /out/financial-a2a-adapter .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates wget && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/financial-a2a-adapter /usr/local/bin/financial-a2a-adapter
ENTRYPOINT ["/usr/local/bin/financial-a2a-adapter"]
