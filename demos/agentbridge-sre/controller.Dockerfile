# syntax=docker/dockerfile:1.7
FROM golang:1.25-bookworm AS build
RUN apt-get update && apt-get install --yes --no-install-recommends ca-certificates && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY backend/go.mod backend/go.sum ./backend/
WORKDIR /src/backend
ENV GOWORK=off
ENV GOFLAGS=-p=1
COPY --from=cfn_source . /src/ioc-scale-cfn-svc
RUN go mod edit -replace github.com/cisco-eti/ioc-scale-cfn-svc=/src/ioc-scale-cfn-svc && go mod download
WORKDIR /src
COPY backend ./backend
WORKDIR /src/backend
RUN go mod edit -replace github.com/cisco-eti/ioc-scale-cfn-svc=/src/ioc-scale-cfn-svc && CGO_ENABLED=0 go build -trimpath -o /out/ioc-proxy-controller ./cmd/ioc-proxy-controller
FROM gcr.io/distroless/static-debian12:nonroot
COPY --from=build /out/ioc-proxy-controller /ioc-proxy-controller
ENTRYPOINT ["/ioc-proxy-controller"]
