# Greenroom's Python reference tool, built on PyLTI1p3. Build from the repository root:
#   docker build -f samples/python-tool/Dockerfile -t greenroom-python-tool .
FROM python:3.15-slim@sha256:08a4c22c92b79ec821a7ad49768480039ee5b7accac3955228e75366e30abc8e
WORKDIR /app
COPY samples/python-tool/requirements.txt ./
# requirements.txt is locked with every package's hash (SAFE-07); see requirements.in.
RUN pip install --no-cache-dir --require-hashes -r requirements.txt
COPY samples/python-tool/app.py ./
EXPOSE 3000
# One worker: the tool keeps its launches, nonces and caches in memory. Threads
# let it serve its key set while it waits for the platform's token endpoint.
CMD ["gunicorn", "--workers", "1", "--threads", "8", "--bind", "0.0.0.0:3000", "--access-logfile", "-", "app:app"]
