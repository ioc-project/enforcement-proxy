#!/usr/bin/env bash
set -euo pipefail
root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cf="${DEMO_CFN_DEPLOYMENT_ROOT:-$root/../ioc-scale-cf-deployment}"
export DEMO_CF_ENV_FILE="$cf/.env"
export NOA_A2A_SAMPLE_ROOT="${NOA_A2A_SAMPLE_ROOT:-$root/../oxp-sample-apps/noa-trip-planner-a2a}"
export DEMO_CREDENTIALS="${DEMO_CREDENTIALS:-$root/.local/hosted-noa-a2a-credentials}"
compose() { docker compose -f "$root/demos/shadi/noa-a2a/compose.yaml" "$@"; }
case "${1:-}" in
  build) compose build noa ;;
  up)
    # Reuse just the existing proxy demo's CF/OXP/audit dependency stack.
    DEMO_CREDENTIALS="$root/.local/hosted-sre-credentials" bash "$root/scripts/demo.sh" sre backend-up
    mkdir -p "$DEMO_CREDENTIALS"
    chmod 700 "$DEMO_CREDENTIALS"
    if [ "${DEMO_SKIP_BUILD:-false}" != true ]; then compose build noa; fi
    compose run --rm config
    compose up -d --no-deps --force-recreate bridge moderator-host schedule-host slim
    compose up -d --no-deps --force-recreate noa
    ;;
  verify) python3 "$root/demos/shadi/noa-a2a/verify.py" ;;
  down) compose down ;;
  config) compose config --quiet; compose config --services ;;
  *) echo 'expected build|up|verify|down|config' >&2; exit 2 ;;
esac
