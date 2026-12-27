# Observability

---

## Logging

### Format

stackd writes structured logs to stdout. The default format is JSON; switch to human-readable text with `LOG_FORMAT=text`:

```yaml
environment:
  - LOG_FORMAT=text   # json (default) or text
  - LOG_LEVEL=info    # debug, info, warn, error
```

### Log Levels

| Level | When to use |
|---|---|
| `debug` | Verbose output including every git operation and compose command |
| `info` | Normal operational events (syncs, applies, server start) |
| `warn` | Recoverable issues (backoff, missing credentials, skipped stacks) |
| `error` | Failures that need attention |

### Structured Fields

JSON log entries include contextual fields depending on the operation:

| Field | Description |
|---|---|
| `repo` | Repository name |
| `stack` | Stack name |
| `err` | Error message (present on warn/error) |
| `sha` | Git commit SHA the entry refers to |
| `from` / `to` | Commits a sync moved between (`from` is empty after a fresh clone) |
| `changedStacks` | Stacks with changed files since they were last applied |
| `forceRecreate` | On `repo synced`: stacks whose containers are recreated. On `stack has changes`: `true`/`false` |
| `files` | Changed files in a stack |
| `backoff` | Backoff duration (on sync failures) |
| `failures` | Consecutive failure count |

### What a Sync Did

When a repo has moved to a new commit (or stackd has just started), a sync logs the commits and the affected stacks, then the files per changed stack:

```json
{"level":"INFO","msg":"repo synced","repo":"dockers","from":"a3f9c12…","to":"b8e2d47…","stacks":12,"changedStacks":["litellm"],"forceRecreate":["litellm"]}
{"level":"INFO","msg":"stack has changes","repo":"dockers","stack":"litellm","sha":"b8e2d47…","files":["stacks/litellm/config.yaml"],"forceRecreate":true}
```

A manual sync that finds nothing new logs `repo already up to date` with the current `sha`. Scheduled syncs log this at `debug` only.

### Viewing Logs

```sh
docker logs -f stackd
```

With `LOG_FORMAT=text` and `LOG_LEVEL=debug`:

```sh
docker logs -f stackd 2>&1 | grep -v "^{"
```

---

## Health Probes

### GET /healthz — Liveness

Always returns `200 OK`. Use this to tell your orchestrator that the process is alive.

```sh
curl http://localhost:8080/healthz
# {"status":"ok"}
```

### GET /readyz — Readiness

Returns `200 OK` once both conditions are met:
- Docker client is connected
- At least one stack has been applied at least once

Returns `503 Service Unavailable` until then:

```json
{
  "status": "not_ready",
  "docker": true,
  "synced": false
}
```

### Docker Compose Healthcheck

Add a healthcheck to your `docker-compose.yml` to integrate with Docker's restart policies:

```yaml
services:
  stackd:
    image: ghcr.io/antnsn/stackd:latest
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost:8080/healthz"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 10s
```

---

## Prometheus Metrics

stackd exposes Prometheus-format metrics at `GET /metrics` (no auth required).

### Metrics Reference

| Metric | Type | Labels | Description |
|---|---|---|---|
| `stackd_sync_total` | Counter | `repo`, `status` | Total git sync attempts, labelled by repo and outcome (`success`, `error`, `skipped`) |
| `stackd_sync_duration_seconds_sum` | Gauge | `repo` | Cumulative seconds spent on successful syncs for a repo |
| `stackd_sync_duration_seconds_count` | Gauge | `repo` | Number of successful syncs counted in the duration sum |
| `stackd_stack_apply_total` | Counter | `stack`, `status` | Total `docker compose up` calls, labelled by stack and outcome (`ok`, `error`) |
| `stackd_containers_running` | Gauge | `stack` | Number of running containers for a stack at last refresh |
| `stackd_last_sync_timestamp` | Gauge | `repo` | Unix timestamp of the last successful sync for a repo |

### Sample Output

```
stackd_sync_total{repo="dockers",status="success"} 42
stackd_sync_total{repo="dockers",status="error"} 1
stackd_sync_duration_seconds_sum{repo="dockers"} 18.3421
stackd_sync_duration_seconds_count{repo="dockers"} 42
stackd_stack_apply_total{stack="dockers/plex",status="ok"} 12
stackd_containers_running{stack="dockers/plex"} 3
stackd_last_sync_timestamp{repo="dockers"} 1717500000
```

### Prometheus Scrape Config

```yaml
scrape_configs:
  - job_name: stackd
    static_configs:
      - targets: ["stackd-host:8080"]
```

### Grafana Dashboard Hints

Suggested panels for a Grafana dashboard:

- **Sync rate** — `rate(stackd_sync_total{status="success"}[5m])` — syncs per second
- **Sync error rate** — `rate(stackd_sync_total{status="error"}[5m])` — errors per second
- **Average sync duration** — `stackd_sync_duration_seconds_sum / stackd_sync_duration_seconds_count`
- **Containers running** — `stackd_containers_running` — gauge panel per stack
- **Last sync age** — `time() - stackd_last_sync_timestamp` — how stale each repo is (alert if > 2× interval)
- **Apply failures** — `increase(stackd_stack_apply_total{status="error"}[1h])` — failed applies in the last hour
- **Goroutine count** — `stackd_goroutines` — should be flat between sync rounds. A steady upward slope means a subprocess is hanging (see [Subprocess leak guard](#subprocess-leak-guard)).
- **Thread high-water mark** — `stackd_threads` — cumulative OS threads created by the Go runtime. Sudden growth correlates with hung subprocesses leaking PIDs into the per-user `nproc` budget.

## Subprocess Leak Guard

stackd shells out to `git`, `ssh`, `docker compose`, and `infisical`. Each invocation now runs in its own process group, and stackd kills the entire group on context cancel (see `internal/execpg`). `GIT_SSH_COMMAND` also enforces `ConnectTimeout`, `ServerAliveInterval`, `ServerAliveCountMax`, and `BatchMode=yes` so a stalled SSH connection cannot wedge a sync forever.

If you observe `stackd_goroutines` or `stackd_threads` climbing without bound — historically this preceded a `runtime: failed to create new OS thread (have N want M)` panic when the process hit `RLIMIT_NPROC` — capture a goroutine dump (`SIGQUIT` to the process) and open an issue.

### Mitigations

- Run the container with a generous nproc limit until you have confirmed the leak is gone in your environment:

  ```bash
  docker run --ulimit nproc=65535:65535 ...
  ```

  Equivalent in `docker-compose.yml`:

  ```yaml
  ulimits:
    nproc: 65535
  ```

- Alert on `stackd_threads` growth: `deriv(stackd_threads[1h]) > 0` sustained for several hours indicates a regression.
