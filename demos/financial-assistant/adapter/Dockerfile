FROM golang:1.25-bookworm AS build
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates curl gcc && rm -rf /var/lib/apt/lists/*
ENV GOFLAGS=-p=1
WORKDIR /src
COPY go.mod go.sum ./
RUN go mod download && go run github.com/agntcy/slim-bindings-go/cmd/slim-bindings-setup
COPY . .
RUN go build -trimpath -o /out/financial-a2a-adapter .

FROM debian:bookworm-slim
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates wget && rm -rf /var/lib/apt/lists/*
COPY --from=build /out/financial-a2a-adapter /usr/local/bin/financial-a2a-adapter
ENTRYPOINT ["/usr/local/bin/financial-a2a-adapter"]
