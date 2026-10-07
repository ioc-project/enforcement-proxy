FROM python:3.12-slim-bookworm
WORKDIR /agent
RUN apt-get update && apt-get install -y --no-install-recommends openssl && rm -rf /var/lib/apt/lists/*
COPY requirements.txt ./
RUN pip install --no-cache-dir -r requirements.txt
COPY app ./app
COPY --from=shared hosted_activity.py /agent/hosted_activity.py
RUN groupadd --gid 10003 agent && useradd --uid 10003 --gid 10003 --create-home agent
USER agent
ENV PYTHONDONTWRITEBYTECODE=1 PYTHONUNBUFFERED=1
CMD ["python", "-m", "app.http_agent"]
