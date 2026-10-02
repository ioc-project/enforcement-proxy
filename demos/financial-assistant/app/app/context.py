"""Per-task correlation shared by demo entrypoints, independent of enforcement."""
from contextvars import ContextVar

traceparent = ContextVar("traceparent", default="")
request_id = ContextVar("request_id", default="")


def current_traceparent():
    return traceparent.get()


def current_request_id():
    return request_id.get()
