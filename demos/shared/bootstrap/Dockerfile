FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod ./
COPY bootstrap/cmd ./bootstrap/cmd
RUN go build -trimpath -ldflags='-s -w' -o /out/demo-bootstrap ./bootstrap/cmd/bootstrap

FROM alpine:3.21
COPY --from=build /out/demo-bootstrap /usr/local/bin/demo-bootstrap
ENTRYPOINT ["/usr/local/bin/demo-bootstrap"]
