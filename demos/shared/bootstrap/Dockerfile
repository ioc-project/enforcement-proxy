FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY bootstrap ./bootstrap
RUN go build -trimpath -ldflags='-s -w' -o /out/demo-bootstrap ./bootstrap

FROM alpine:3.21
COPY --from=build /out/demo-bootstrap /usr/local/bin/demo-bootstrap
ENTRYPOINT ["/usr/local/bin/demo-bootstrap"]
