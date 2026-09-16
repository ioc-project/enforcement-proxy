FROM golang:1.25-alpine AS build
WORKDIR /src
COPY go.mod go.sum ./
COPY fake-ce ./fake-ce
RUN go build -trimpath -ldflags='-s -w' -o /out/demo-fake-ce ./fake-ce

FROM alpine:3.21
RUN adduser -D -H -u 65532 demo
COPY --from=build /out/demo-fake-ce /usr/local/bin/demo-fake-ce
USER demo
EXPOSE 18000
ENTRYPOINT ["/usr/local/bin/demo-fake-ce"]
