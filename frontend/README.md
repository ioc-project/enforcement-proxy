# Enforcement Proxy Explorer

React 19/TypeScript explorer based on the sibling `ioc-proxy/frontend` template. It uses Vite,
Tailwind CSS v4, shadcn/Radix components, TanStack Query and DataTable, Axios, Recharts, React
Router, Yarn 4 and Playwright. The API clients in `src/api/generated/proxy` come from the proxy's
protobuf/OpenAPI contracts; do not edit them by hand.

## Run locally

Start the controller HTTP BFF on port 8082, then run:

```sh
cd frontend
yarn install
yarn dev
```

Open <http://localhost:5175>. The browser calls `http://127.0.0.1:8082` directly. To use another
controller origin, set `VITE_API_BASE_URL=http://127.0.0.1:18082` before starting Vite. The
controller enables read-only CORS for the explorer.

The dashboard calls `GET /v1/metrics?window=1h|12h|24h|3d|7d`. The audit table calls
`GET /v1/audit-records` and `/v1/audit-records/filters`; detail calls
`GET /v1/audit-records/{audit_record_id}`. Metrics count persisted audit evidence only. They do
not include journal drops, bypassed traffic, or a proof that every interaction was captured.

## Build and check

```sh
yarn build
yarn lint:check
yarn e2e
```

Playwright uses mocked BFF responses to verify dashboard metrics, the audit DataTable/detail flow
and the 404 page. Activity trace/span filters are exact matches; detail shows the activity
span or “Not available” for historical records. To regenerate the checked-in TypeScript clients after a proto change, run
`yarn generate-bff`. This first generates OpenAPI from
`../backend/api/spec/proto/ioc/proxy/v1/{audit_service,metrics_service}.proto` and then TypeScript.

## Container and Kubernetes

`docker build -f deployments/docker/Dockerfile.enforcement-proxy-frontend -t ioc-enforcement-proxy-ui:dev frontend` produces an Nginx image that serves the SPA and emits a runtime
`PUBLIC_API_BASE_URL` configuration (default `http://127.0.0.1:8082`). It does not proxy API
requests. In Kubernetes, set `frontend.enabled=true`, `frontend.apiBaseUrl` to a browser-visible
BFF origin, and `images.frontend`; provide the image to the cluster, then port-forward the
frontend Service. The chart does not create a public Ingress.

The detail page shows all current AuditRecord fields, including capture flags, optional
modified/injected forms and provenance. A returned allow is not treated as proof of forwarding;
the applied outcome and upstream invocation state remain separate.

Hosted SHADi records show sender/receiver authorization, evaluation and message
IDs, and "Execution not observed". Their unknown applied outcome/upstream state
is not inferred from CF's returned disposition. These records remain included in
dashboard persisted-record totals, but do not increment applied-allow/block counts.
