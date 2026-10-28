# Enforcement Proxy Explorer

This Explorer is a **local proxy-debug tool**, backed by internal debug audit storage. It is not
part of the production proxy deployment. Production audit records go to CFN; the proxy owns no
production UI or database. CFN record delivery remains pending (`hck.2`, `hck.3`), independently
of the implemented local Settings page.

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

Open <http://localhost:5175>. The browser calls `/api` on the UI origin; Vite forwards it to
`http://127.0.0.1:8082`, stripping `/api`. To use another controller, start Vite with
`API_UPSTREAM_URL=http://127.0.0.1:18082 yarn dev`. This supports settings writes without adding
backend CORS. `VITE_API_BASE_URL` remains an optional browser-side override; settings writes
require an endpoint on the UI origin or an existing deployment boundary that permits PATCH.
See [.env.sample](.env.sample). For an older local `.env` with a direct `VITE_API_BASE_URL`,
move that backend URL to `API_UPSTREAM_URL` and set `VITE_API_BASE_URL=/api`.

The dashboard calls `GET /v1/metrics?window=1h|12h|24h|3d|7d`. The audit table calls
`GET /v1/audit-records` and `/v1/audit-records/filters`; detail calls
`GET /v1/audit-records/{audit_record_id}`. Metrics count persisted audit evidence only. They do
not include journal drops, bypassed traffic, or a proof that every interaction was captured.
Dashboard data is wrapped in mutually exclusive loading, error and success states. A failed
refresh replaces the figures/charts with the retryable page error state, rather than showing
an error banner above cached metrics. The header and period/refresh controls stay available.
Audit Flows, Audit Records and both detail pages follow the same state contract. Listing
wrappers include the full data card and its counters/controls; page headings/breadcrumbs
remain visible. Empty results and dedicated not-found states are unchanged. Retry controls
are disabled while their request is in flight.

Audit Flows (`/audit-flows`) groups records by their existing correlation `trace_id`. Its
card list, sheet filters and detail (`/audit-flows/:traceId`) follow the IoC Proxy explorer
template. List cards use compact source/destination and outcome badges, context counters and
protocols, and abbreviated IDs with full-value tooltips. Details reuse the compact summary with
the correlation ID shown only in the page header. The detail has Audit Records (chronological
rows with the total count in the tab and an 80vw record-detail sheet) and Agent
Flow (React Flow/ELK graph, zoom and minimap) tabs. Blocked/not-called evidence is distinct
from upstream delivery. The graph aggregates the entire flow, not only the loaded record page.
The record list uses compact agent and state badges, with full identifiers in the sheet.
Graph totals and protocol legends follow the selected protocol, and connection evidence
separates applied outcomes from upstream invocation in a collapsible shadcn Accordion, open
by default. Captures display valid JSON with syntax
highlighting and formatted/raw modes without changing numeric tokens or duplicate keys;
invalid JSON stays as original text, and non-UTF-8 bodies stay base64.

The generated `AuditFlowService` calls `GET /v1/audit-flows`, `/v1/audit-flows/filters`,
`/v1/audit-flows/{trace_id}/detail` and `/v1/audit-flows/{trace_id}/audit-records`. Filters
select complete flows, so summaries retain nonmatching members. Empty IDs are excluded;
shared span IDs never merge records. No separate tracing service is used.

Settings (`/settings`) reads `GET /v1/settings`. The Audit store tab contains the Audit persistence card, which opens a sheet form
that uses `PATCH /v1/settings` to select Internal database, CFN, Internal database and CFN, or
None. The active mode changes after a successful response; failed updates keep the form open
for retry. The card shows the active mode and each destination's behavior; the sheet separates
the current mode from the preview after saving. Shared API state components handle loading,
errors and retry, and standard bottom-right toasts report refresh/save progress and results.
Cancel discards unsaved edits. Changes affect only the receiving backend process
until restart, when `AUDIT_PERSISTENCE_MODE` initializes it again (default: internal).
CFN delivery remains unimplemented: CFN currently stores nothing, while Internal database
and CFN currently stores only internally. The card and form make this limitation visible.
No new credentials or frontend environment setting controls the persistence mode.

## Build and check

```sh
yarn build
yarn lint:check
yarn e2e
```

Audit Records retains its DataTable, columns, row-click details and 10 records per page by default,
inside the same page/card header and controls as Audit Flows. Both filter sheets follow the Audit Records sheet layout.
The Audit Records table and footer align with the header padding; rows have additional vertical
spacing and capitalized, color-consistent disposition/outcome badges. Empty states distinguish
no persisted records from filters with no matches and a page outside the available results.
Interface copy is capitalized globally, including portals; identifiers and captured payloads retain their case.

Playwright uses mocked BFF responses to verify dashboard metrics, the audit card-list/detail flow,
Audit Flows navigation/filtering/record pagination/graph evidence, Settings save/cancel/error
recovery for all four destinations, mobile layout and the 404 page.
Use `E2E_PORT=5186 yarn e2e` to run a separate test server without reusing another dev session.
Backend PostgreSQL integration tests independently exercise aggregation and the real HTTP gateway.
Activity trace/span filters are exact matches; detail shows the activity
span or “Not available” for historical records. To regenerate the checked-in TypeScript clients after a proto change, run
`yarn generate-bff`. This first generates OpenAPI from
`../backend/api/spec/proto/ioc/proxy/v1/*.proto` and then TypeScript.

## Container and Kubernetes

`docker build -f deployments/docker/Dockerfile.enforcement-proxy-frontend -t ioc-enforcement-proxy-ui:dev frontend` produces an Nginx image that serves the SPA and emits a runtime
`PUBLIC_API_BASE_URL` configuration (default `/api`). Nginx proxies `/api/` to
`API_UPSTREAM_URL` (default `http://127.0.0.1:8082`), stripping `/api/` and preserving the
HTTP method/body. Configure this server-side upstream to an address reachable from the
frontend container. Compose/NOA configure their mediation-core service; Helm defaults to the
chart's mediation-core Service. In Kubernetes, set `frontend.enabled=true` and `images.frontend`,
provide the image to the cluster, then port-forward the frontend Service. The optional
`frontend.apiUpstreamUrl` overrides its upstream; `frontend.apiBaseUrl` defaults to `/api`.
The chart does not create a public Ingress. Vite dev and preview both use the same API proxy.

The detail page shows all current AuditRecord fields, including capture flags, optional
modified/injected forms and provenance. A returned allow is not treated as proof of forwarding;
the applied outcome and upstream invocation state remain separate.
Details use compact agent/protocol summaries, separate state tiles, DateHover and copy controls.
Optional empty correlation/decision fields remain available in accordions. Observed captures
use the full width when no modified form exists; absent modified/injected forms are compact
collapsible states. Metadata keeps exact key/value casing. Tabs survive reload via `tab` on the
full page and `record_tab` inside a flow sheet, without changing the parent flow view. Refresh
waits for the response and reports failure through the page error state rather than displaying
cached evidence alongside an error notice.

Unknown routes follow the IoC Proxy recovery template, with the complete raw path and full-card
links to Dashboard, Audit Flows and Audit Records in sidebar order. Keyboard focus is visible.
