# syntax=docker/dockerfile:1.7
FROM rust:1.98.1-bookworm AS build
RUN apt-get update && apt-get install -y --no-install-recommends cmake clang pkg-config protobuf-compiler && rm -rf /var/lib/apt/lists/*
COPY --from=shadi / /src/shadi/
COPY demos/financial-assistant/shadi /src/proxy/demos/financial-assistant/shadi/
WORKDIR /src/proxy/demos/financial-assistant/shadi
RUN --mount=type=cache,id=hooks-cargo,target=/usr/local/cargo/registry \
    --mount=type=cache,id=financial-shadi-target,target=/src/proxy/demos/financial-assistant/shadi/target \
    cargo test --locked && cargo build --locked && cp target/debug/hooks-host /usr/local/bin/hooks-host

FROM ioc-financial-http-agent:dev
COPY --from=build /usr/local/bin/hooks-host /usr/local/bin/hooks-host
COPY demos/financial-assistant/shadi/*.py /agent/
ENTRYPOINT ["hooks-host"]
