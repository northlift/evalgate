# syntax=docker/dockerfile:1
# Pinned official Python base image; update deliberately with a reviewed digest.
FROM python:3.12.12-slim@sha256:f3fa41d74a768c2fce8016b98c191ae8c1bacd8f1152870a3f9f87d350920b7c

ARG VERSION=0.1.8

LABEL org.opencontainers.image.title="EvalGate Worker" \
      org.opencontainers.image.description="Deterministic synthetic evaluation worker for EvalGate" \
      org.opencontainers.image.version="${VERSION}" \
      org.opencontainers.image.licenses="Apache-2.0"

ENV PYTHONDONTWRITEBYTECODE=1 \
    PYTHONUNBUFFERED=1 \
    PYTHONPATH=/app

WORKDIR /app

COPY worker/src/evalgate_worker/__init__.py /app/evalgate_worker/__init__.py
COPY worker/src/evalgate_worker/__main__.py /app/evalgate_worker/__main__.py
COPY worker/src/evalgate_worker/main.py /app/evalgate_worker/main.py
COPY internal/suite/tool-use-regression.json /app/evalgate_worker/suite.json

RUN chmod 0644 /app/evalgate_worker/*.py /app/evalgate_worker/suite.json

USER 65532:65532

ENTRYPOINT ["python", "-m", "evalgate_worker"]
