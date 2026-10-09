# Financial Assistant Client

React client for the standalone supervised MAS demo. It talks only to the Loan
Advisor through the local `/agent/` reverse proxy. The advisor owns all A2A
delegation to credit and fraud specialists; those services have no client UI.

The production image serves the static application with Nginx. At startup,
`AGENT_URL` is written to `/config.js`; Compose keeps the default `/agent` and
Nginx forwards that path to `loan-advisor:8082`.

Run the complete demo from the repository root:

```bash
make demo name=financial-assistant
```

Then open `http://127.0.0.1:5173`.
