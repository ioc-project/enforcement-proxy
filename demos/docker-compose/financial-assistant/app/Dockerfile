FROM ioc-slim-shadi-worker-runtime:dev

COPY --chown=ioc:ioc app /app/financial_assistant

CMD ["python", "-m", "financial_assistant.worker"]
