# syntax=docker/dockerfile:1.7
ARG HTTP_AGENT_IMAGE=ioc-financial-http-agent:dev
FROM rust:1.98.1-bookworm AS build
RUN apt-get update && apt-get install -y --no-install-recommends cmake clang pkg-config protobuf-compiler && rm -rf /var/lib/apt/lists/*
COPY --from=shadi / /src/shadi/
COPY demos/shared/shadi-host /src/proxy/demos/shared/shadi-host/
WORKDIR /src/proxy/demos/shared/shadi-host
RUN --mount=type=cache,id=hooks-cargo,target=/usr/local/cargo/registry \
    --mount=type=cache,id=financial-shadi-target,target=/src/proxy/demos/shared/shadi-host/target \
    cargo test --locked && cargo build --locked && cp target/debug/hooks-host /usr/local/bin/hooks-host

FROM ${HTTP_AGENT_IMAGE}
ENV PYTHONPATH=/agent
COPY --from=build /usr/local/bin/hooks-host /usr/local/bin/hooks-host
COPY demos/docker-compose/financial-assistant/shadi/*.py /agent/
COPY demos/shared/hosted_activity.py /agent/hosted_activity.py
COPY demos/shared/hosted_config.py /agent/hosted_config.py
ENTRYPOINT ["hooks-host"]

COPY demos/shared/hosted_api.py demos/shared/hosted_agent.py demos/shared/remediation_worker.py /agent/
COPY demos/shared/hosted_setup.py /agent/
