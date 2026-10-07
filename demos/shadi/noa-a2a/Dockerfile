FROM python:3.13-slim-trixie
COPY --from=ghcr.io/astral-sh/uv:0.5.26 /uv /bin/uv
COPY --from=sample /pyproject.toml /README.md /sample/
COPY --from=sample /uv.lock /sample/uv.lock
COPY --from=sample /src /sample/src
WORKDIR /sample
ENV UV_PROJECT_ENVIRONMENT=/app
RUN uv sync --frozen --no-dev --no-editable && uv pip install --python /app/bin/python 'slim-bindings==1.4.1' 'slima2a==0.6.1'
COPY sample-overlay/ /sample/
ENV PYTHONPATH="/sample/src"
ENV PATH="/app/bin:$PATH"
CMD ["python", "-m", "noa_trip_planner.api"]
