# syntax=docker/dockerfile:1.7
FROM golang:1.25-alpine AS build
RUN apk add --no-cache git
ENV GOPRIVATE=github.com/cisco-eti/* GONOSUMDB=github.com/cisco-eti/*
WORKDIR /src
COPY go.mod go.sum ./
COPY oxp ./oxp
RUN --mount=type=secret,id=github_token,required=true \
    trap 'rm -f /root/.gitconfig' EXIT; \
    token="$(cat /run/secrets/github_token)" && \
    git config --global url."https://x-access-token:${token}@github.com/".insteadOf "https://github.com/" && \
    go mod download
COPY fake-ce/cmd ./fake-ce/cmd
RUN CGO_ENABLED=0 go build -trimpath -ldflags='-s -w' -o /out/demo-fake-ce ./fake-ce/cmd/fake-ce

FROM alpine:3.21
RUN apk add --no-cache ca-certificates && adduser -D -H -u 65532 demo
COPY --from=build /out/demo-fake-ce /usr/local/bin/demo-fake-ce
USER demo
EXPOSE 18000 18001
ENTRYPOINT ["/usr/local/bin/demo-fake-ce"]
