# Security

---

## Dashboard Authentication

The API always requires a bearer token. If you do not set one, stackd generates a random token on first start and writes it to `<CLONE_DIR>/dashboard_token` (default `/var/lib/stackd/repos/dashboard_token`):

```sh
docker exec stackd cat /var/lib/stackd/repos/dashboard_token
```

The file is only written once. It is lost if the container is recreated and `CLONE_DIR` is not mounted, while the token itself stays in the database. If you no longer have the token, set `DASHBOARD_TOKEN` as shown below; it takes precedence.

To choose the token yourself:

**Option 1 — environment variable** (takes precedence, requires restart to change):

```yaml
environment:
  - DASHBOARD_TOKEN=your-secret-token
```

**Option 2 — Settings UI** (no restart needed, stored **unencrypted** in the database):

Open the dashboard → **Settings → General** → set **Dashboard Token** → Save.

The dashboard UI sends the token automatically. When calling the API directly, include it in the `Authorization` header:

```sh
curl -H "Authorization: Bearer your-secret-token" http://localhost:8080/api/status
```

For WebSocket connections (web shell) and event streams (logs, activity), pass the token as a `?token=` query parameter, since browsers cannot send custom headers for them.

If the token is missing or incorrect, the server returns `401 Unauthorized` with a `WWW-Authenticate: Bearer realm="stackd"` header.

### Always-Public Endpoints

The following endpoints bypass auth regardless of `DASHBOARD_TOKEN`:

| Endpoint | Reason |
|---|---|
| `GET /` | Dashboard HTML (no secrets exposed) |
| `GET /assets/*` | Static JS/CSS bundles |
| `GET /healthz` | Liveness probe — must be accessible to orchestrators |
| `GET /readyz` | Readiness probe — must be accessible to orchestrators |
| `GET /metrics` | Prometheus scrape — typically protected at the network level |

---

## Rate Limiting

Manual sync requests (`POST /api/sync/{repo}`) are rate-limited per repo to prevent abuse. The default window is **5 seconds**; configure it with `SYNC_RATE_LIMIT_SECONDS`:

```yaml
environment:
  - SYNC_RATE_LIMIT_SECONDS=10   # at most one manual sync per 10 seconds per repo
```

When the limit is exceeded the server returns `429 Too Many Requests`:

```json
{"status": "rate_limited", "repo": "myrepo"}
```

---

## Security Response Headers

stackd adds the following headers to every HTTP response:

| Header | Value | Purpose |
|---|---|---|
| `X-Content-Type-Options` | `nosniff` | Prevents MIME-sniffing attacks |
| `X-Frame-Options` | `DENY` | Blocks clickjacking via iframes |
| `Referrer-Policy` | `strict-origin-when-cross-origin` | Limits referrer information leakage |

---

## Secrets Masking

Environment variable values whose names contain `TOKEN`, `SECRET`, `KEY`, `PASSWORD`, `PASS`, or `CREDENTIAL` are replaced with `[redacted]` in the container details shown in the dashboard and API. Credentials embedded in git URLs are removed from logs and error messages.

Output from `docker compose` and from containers is **not** masked. If a tool prints a secret, it appears in the logs.

---

## Production Hardening

### Use a Strong DASHBOARD_TOKEN

Anyone with the token can trigger syncs and open a shell in your containers. If you set it yourself, generate it:

```sh
openssl rand -hex 32
```

Set it via the `DASHBOARD_TOKEN` environment variable or through the Settings UI.

### Run Behind a Reverse Proxy with TLS

Expose stackd through nginx or Caddy rather than directly on the internet. Example Caddy snippet:

```
stackd.example.com {
    reverse_proxy localhost:8080
}
```

Example nginx snippet:

```nginx
server {
    listen 443 ssl;
    server_name stackd.example.com;

    ssl_certificate     /etc/ssl/certs/stackd.crt;
    ssl_certificate_key /etc/ssl/private/stackd.key;

    location / {
        proxy_pass http://127.0.0.1:8080;
        proxy_set_header Host $host;
        proxy_set_header X-Real-IP $remote_addr;
        # Required for SSE log streaming and WebSocket web shell
        proxy_buffering off;
        proxy_read_timeout 3600s;
        proxy_http_version 1.1;
        proxy_set_header Upgrade $http_upgrade;
        proxy_set_header Connection "upgrade";
    }
}
```

### Restrict Docker Socket Access

The Docker socket (`/var/run/docker.sock`) grants root-equivalent access to the host. Consider using a Docker socket proxy (e.g. [Tecnativa/docker-socket-proxy](https://github.com/Tecnativa/docker-socket-proxy)) to restrict which Docker API calls stackd can make.

### Keep SECRET_KEY Safe

`SECRET_KEY` encrypts all sensitive values in the database (SSH private keys, tokens). Back it up separately from the database. If lost, stored secrets are permanently unrecoverable — you would need to re-enter all SSH keys and tokens.
