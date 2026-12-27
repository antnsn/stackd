# SSH Setup

stackd uses SSH to authenticate with git hosts when cloning and pulling private repositories. SSH keys are managed through the dashboard **Settings UI** and stored encrypted in the stackd database — no volume mounts or env vars required.

---

## Why SSH Is Needed

Git over HTTPS requires interactive credentials that cannot be automated safely. SSH key authentication is non-interactive, works with all major git hosts (GitHub, GitLab, Gitea, self-hosted), and lets you scope access to a single deploy key per repository.

For public repositories, no authentication is needed — leave the auth method set to **None** when adding the repo.

---

## Supported Key Types

| Key Type | Recommended | Notes |
|---|---|---|
| Ed25519 | ✅ Yes | Smallest, fastest, most secure. Use this. |
| RSA (4096-bit) | ✓ Supported | Widely compatible fallback |
| ECDSA | ✓ Supported | Less common |
| DSA | ❌ No | Disabled by modern OpenSSH |

Generate an Ed25519 key:

```sh
ssh-keygen -t ed25519 -C "stackd-deploy" -f ~/.ssh/id_ed25519_stackd
```

Add the **public key** (`id_ed25519_stackd.pub`) as a deploy key in your git host's repository settings. Read-only access is sufficient.

---

## Adding an SSH Key in the Settings UI

1. Open the stackd dashboard → **Settings → SSH Keys**
2. Click **Add SSH Key**
3. Paste the contents of your **private key** file (e.g. `cat ~/.ssh/id_ed25519_stackd`)
4. Give it a name (e.g. `github-deploy`) and save

The key is encrypted with `SECRET_KEY` before being stored in the database and is never logged in plaintext.

To use the key for a repository:

1. Go to **Settings → Repositories** → select your repo → **Edit**
2. Set **Auth Method** to **SSH Key** and select the key you just added
3. Save

---

## How stackd Handles known_hosts

stackd trusts a git host the first time it connects and stores the host key in `<CLONE_DIR>/.ssh/known_hosts`. If the key changes later, the connection is refused. This applies to every host (GitHub, GitLab, self-hosted Gitea, …), and you do not need to add keys in advance.

Set `SSH_KNOWN_HOSTS_DIR` to use another directory. stackd also writes decrypted SSH keys there while a sync is running, so it must be writable and private to stackd. `known_hosts` is lost with the container unless the directory is mounted, and the host is then trusted anew.

---

## Troubleshooting

### Permission denied (publickey)

- Confirm the **public key** is added as a deploy key in the repository settings on your git host
- Confirm the correct SSH key is selected for the repo in **Settings → Repositories**
- Test SSH auth from within a running stackd container:

```sh
docker exec -it stackd ssh -T git@github.com
```

Expected output: `Hi username! You've successfully authenticated…`

### Host key verification failed

The host's key differs from the one stackd stored earlier. Check that the change is legitimate, for example against the fingerprints your git host publishes. Then remove the old key and sync again:

```sh
docker exec stackd ssh-keygen -R github.com -f /var/lib/stackd/repos/.ssh/known_hosts
```

### Repository not found / access denied

- The deploy key must have **read** access to the repository
- Confirm the git remote URL uses SSH format: `git@github.com:org/repo.git` (not `https://`)
- Verify the correct SSH key is selected in Settings → Repositories for that repo
