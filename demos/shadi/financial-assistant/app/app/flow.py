import logging
import re

from ioc_slim_worker import current_request_id, current_traceparent


logger = logging.getLogger("financial-assistant")
_TRACEPARENT = re.compile(r"^00-([0-9a-f]{32})-([0-9a-f]{16})-[0-9a-f]{2}$")


def trace_id_from_traceparent(traceparent: str | None) -> str:
    match = _TRACEPARENT.fullmatch((traceparent or "").strip())
    return match.group(1) if match else "unknown"


def log_flow(
    component: str,
    event: str,
    *,
    traceparent: str | None = None,
    request_id: str | None = None,
    **fields: object,
) -> None:
    carrier = traceparent if traceparent is not None else current_traceparent()
    match = _TRACEPARENT.fullmatch((carrier or "").strip())
    values = {
        "trace_id": trace_id_from_traceparent(carrier),
        "span_id": match.group(2) if match else "unknown",
        "request_id": request_id or current_request_id() or "unknown",
        **fields,
    }
    context = " ".join(
        f"{key}={re.sub(r'\s+', '_', str(values[key]))}"
        for key in sorted(values)
        if values[key] is not None
    )
    logger.info("flow component=%s event=%s %s", component, event, context)
