FROM golang:1.25-bookworm AS propose
WORKDIR /src
COPY demos/shared/oxp ./
RUN --mount=type=cache,target=/go/pkg/mod --mount=type=cache,target=/root/.cache/go-build \
    CGO_ENABLED=0 go build -trimpath -o /out/demo-propose ./cmd/propose

FROM python:3.12-slim-bookworm AS runtime
RUN apt-get update && apt-get install -y --no-install-recommends openssl && rm -rf /var/lib/apt/lists/*
WORKDIR /app
COPY demos/docker-compose/financial-assistant/app/requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt
COPY --from=propose /out/demo-propose /usr/local/bin/
COPY demos/docker-compose/financial-assistant/app/app ./app
COPY demos/docker-compose/financial-assistant/envoy/setup.py /opt/setup.py
COPY demos/shared/envoy/config/envoy_helpers.py /opt/envoy_helpers.py
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
USER 65532:65532
CMD ["python", "-m", "app.http_agent"]

FROM runtime AS test
COPY demos/docker-compose/financial-assistant/app/tests ./tests
RUN python -m unittest discover -s tests -v

FROM runtime AS final
