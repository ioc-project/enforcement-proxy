FROM rust:1.98.1-bookworm AS rust-build
RUN apt-get update && apt-get install -y --no-install-recommends cmake clang libclang-dev protobuf-compiler && rm -rf /var/lib/apt/lists/*
WORKDIR /src
COPY Cargo.toml Cargo.lock rust-toolchain.toml ./
COPY crates ./crates
COPY demos/shared/shadi-host ./demos/shared/shadi-host
RUN --mount=type=cache,target=/usr/local/cargo/registry \
    --mount=type=cache,target=/usr/local/cargo/git \
    --mount=type=cache,target=/src/target \
    cargo build --locked -p ioc-demo-shadi-host && cp target/debug/ioc-demo-shadi-host /usr/local/bin/

FROM golang:1.25-bookworm AS go-build
WORKDIR /src
COPY demos/shared/oxp ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /out/demo-propose ./cmd/propose

FROM python:3.12-slim-bookworm
RUN apt-get update && apt-get install -y --no-install-recommends openssl && rm -rf /var/lib/apt/lists/*
RUN pip install --no-cache-dir mcp==1.26.0 httpx==0.28.1
COPY --from=rust-build /usr/local/bin/ioc-demo-shadi-host /usr/local/bin/
COPY --from=go-build /out/demo-propose /usr/local/bin/
COPY demos/shared/shadi-host/config/setup.py /opt/setup.py
COPY demos/docker-compose/financial-assistant/app/app /app/app
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
RUN mkdir -p /run/host && chown 65532:65532 /run/host
USER 65532:65532
WORKDIR /app
ENTRYPOINT ["ioc-demo-shadi-host"]
