# Installation

## Prerequisites

- **Docker ≥ 20.10** with the **Docker Compose plugin** (`docker compose`, not `docker-compose`)
- **Docker socket** access — stackd calls the Docker daemon to manage stacks
- A strong random value for `SECRET_KEY` — generate one with `openssl rand -hex 32`

---

## Minimal Setup

Create a `docker-compose.yml` on your host:

```yaml
services:
  stackd:
    container_name: stackd
    image: ghcr.io/antnsn/stackd:latest
    environment:
      - SECRET_KEY=change-me-use-openssl-rand-hex-32
      - DB_URL=sqlite:///data/stackd.db
      - PORT=8080
    volumes:
      - /path/to/stackd-data:/data
      - /var/lib/stackd/repos:/var/lib/stackd/repos  # must be the same path on both sides
      - /var/run/docker.sock:/var/run/docker.sock
    ports:
      - "8080:8080"
    restart: unless-stopped
    healthcheck:
      test: ["CMD", "curl", "-f", "http://localhost:8080/healthz"]
      interval: 30s
      timeout: 5s
      retries: 3
      start_period: 10s
```

Start stackd:

```sh
docker compose up -d
```

Open `http://localhost:8080` and use the **Settings → Repositories** page to add your first repository.

---

## Adding Your First Repository

Repositories are configured through the Settings UI — not environment variables.

1. Open the dashboard → **Settings → Repositories → Add Repository**
2. Enter the repository URL:
   - SSH (private repos): `git@github.com:org/repo.git`
   - HTTPS (public repos): `https://github.com/org/repo.git`
3. Set the **branch** (default: `main`), **stacks directory** (path within the repo to the folder containing stack subdirectories), and **sync interval**
4. Choose an **auth method**:
   - **SSH key** — select a key you've added under Settings → SSH Keys
   - **Personal Access Token (PAT)** — enter a token (stored encrypted)
   - **None** — for public repositories
5. **Save** — stackd will immediately attempt a sync

---

## Volume Mount Reference

| Host Path | Container Path | Why |
|---|---|---|
| `/path/to/stackd-data` | `/data` | Persists `stackd.db` — contains all repos, SSH keys, and settings |
| `/var/lib/stackd/repos` | `/var/lib/stackd/repos` | Git clones. Must be a bind mount with the **same path on both sides**, see below |
| `/var/run/docker.sock` | `/var/run/docker.sock` | Docker socket so stackd can run `docker compose` |

You do not need to pre-clone anything; stackd clones repositories into `CLONE_DIR` (default: `/var/lib/stackd/repos`) itself.

### Why the clone path must be identical

`docker compose` runs inside the stackd container, but the Docker daemon resolves bind mounts on the **host**. A stack with `./config.yaml:/app/config.yaml` is turned into `/var/lib/stackd/repos/<repo>/<stacks dir>/<stack>/config.yaml`, and the daemon looks for that path on the host. With a named volume, or a different host path, the file is not there: Docker creates an empty directory in its place and the container never sees your config.

If you change `CLONE_DIR`, use the new path on both sides of the mount.

### Moving an existing install to the bind mount

> **Check for data first.** Relative mounts have been resolved on the host all along, so `/var/lib/stackd/repos` there may hold **real data** (e.g. a database behind `./data:/data`), not just empty directories. Do not delete anything there until you have checked.

1. Stop stackd: `docker compose stop stackd`. Also stop the containers of every stack that uses relative mounts.
2. If `/var/lib/stackd/repos/<repo>` exists on the host, move it aside, since stackd cannot clone into a non-empty directory:
   `mv /var/lib/stackd/repos/<repo> /var/lib/stackd/<repo>.old`
3. Remove the stopped containers of those stacks (`docker rm <container>`). Otherwise compose starts them again with their old mounts.
4. If `<repo>.old` holds data, prevent stackd from starting those stacks on empty directories: clone the repository to `/var/lib/stackd/repos/<repo>` yourself as root, with the same URL and branch as in stackd, and copy each data directory to the same place in the clone with `cp -a`. Leave out the empty directories Docker created in place of config files.
5. Replace the volume with the bind mount above and run `docker compose up -d stackd`. stackd clones what is missing and starts the stacks.
6. Check that the stacks have their data before you delete `<repo>.old`.

---

## First-Run Checklist

1. **`SECRET_KEY` is set** — required; stackd exits immediately without it
2. **`DB_URL` points into a mounted volume** — otherwise configuration is lost on container restart
3. **Docker socket is mounted** — `docker compose` cannot run without it
4. **Clone directory is bind-mounted with the same path on both sides** — otherwise relative mounts in stacks do not work
5. **Dashboard port is published** — add `ports: ["8080:8080"]`
6. **At least one repository is configured** — use Settings → Repositories after first start

---

## Multi-Repo Setup

Add as many repositories as you need through the Settings UI. Each repository syncs independently with its own interval and stacks directory. See [Multi-Repo Setup](multi-repo.md) for patterns and tips.

---

## Upgrading

stackd follows a rolling release model. To upgrade to the latest version:

```sh
docker compose pull stackd
docker compose up -d stackd
```

To pin to a specific release, replace `latest` with a version tag:

```yaml
image: ghcr.io/antnsn/stackd:v1.2.3
```

Available tags are listed at [ghcr.io/antnsn/stackd](https://github.com/antnsn/stackd/pkgs/container/stackd).
