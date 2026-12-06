# ngumpul-host

> A quiet, self-hosted community portal for sharing your home server with friends.

Built for people who own a home server or VPS and don't want to run it alone. Instead of letting spare CPU and RAM sit idle—or trying to explain over chat what's running on your machine—**ngumpul-host** gives you one place to:

- **Showcase what's hosted on your server** — every project, bot, and experiment has a public page with its live status, cover image, tech stack, and README.
- **Invite friends to host their projects** — friends can browse what's already running and submit a hosting request (like submitting to a small jam or showcase) with their repository URL, preferred subdomain, cover image, and deployment notes or documentation.
- **Stay in full control as the operator** — ngumpul-host is a **management and discovery layer**, not an auto-deploy PaaS. You review each request, deploy the container yourself (with Docker, Podman, Dokploy, Coolify, or bare metal), and publish the live URL back to the catalog.
- **Share real server health** — visitors see actual Linux kernel telemetry (CPU, memory, disk, uptime, and reboot gap history) without exposing container internals or SSH access.

Stack: **Go** · **SvelteKit** · **PostgreSQL** · **Nginx** · **Docker**

---

## Screenshots

| Home & Hardware Telemetry | Hosted Projects Catalog |
|---|---|
| ![Home page](asset/screenshots/home.png) | ![Projects catalog](asset/screenshots/projects.png) |

| Project Detail Page | Hosting Request Submission |
|---|---|
| ![Project detail](asset/screenshots/project-detail.png) | ![Hosting request form](asset/screenshots/hosting-request.png) |

| System Status & Availability |
|---|
| ![System status](asset/screenshots/status.png) |

---

## How It Works

1. **You set up the node** — boot ngumpul-host on your home server or VPS and complete `/setup` to set your node domain and operator account.
2. **You share it with friends** — keep registration `INVITE_ONLY`, `OPEN`, or `CLOSED` from the operator console.
3. **Friends submit projects** — they fill out the hosting request form (`/me/requests`) with a short description, 16:9 cover image, repository link, tech stack, preferred subdomain, and optional deployment notes / `.md` documentation.
4. **You deploy & publish** — you review the request in `/admin/requests`, spin up the service on your server however you prefer, and mark it complete with the public URL. It immediately appears in `/projects` with live health checks.

---

## Quick Install

```bash
git clone https://github.com/Ijon6k/ngumpul-host.git
cd ngumpul-host
cp .env.example .env
```

Edit `.env` — at minimum change these two:

```env
POSTGRES_PASSWORD=your_secure_password
SESSION_SECRET=a_random_32_character_secret_here
```

Then pull images and run:

```bash
docker compose up -d
```

Open `http://localhost:1111` — on first boot you'll be guided through the
`/setup` page to configure the canonical node domain and create the primary
administrator account.

---

## Compose Files

| File | Purpose |
|---|---|
| `docker-compose.yml` | **Production** — pulls pre-built images from GHCR. Use this for self-hosting. |
| `docker-compose.dev.yml` | **Development** — builds from source. Use this when contributing. |

### Production (pre-built images)

```bash
docker compose up -d
```

### Development (build from source)

```bash
docker compose -f docker-compose.dev.yml up --build
```

---

## Environment Variables

Copy `.env.example` to `.env` and set:

| Variable | Required | Description |
|---|---|---|
| `NGINX_PORT` | — | Port to expose. Default `1111` |
| `POSTGRES_PASSWORD` | ✓ | PostgreSQL password |
| `SESSION_SECRET` | ✓ | Random string ≥ 32 chars |
| `SESSION_SECURE` | — | Set `true` when behind HTTPS |
| `STORAGE_DRIVER` | — | `local` (disk) or `s3` (SeaweedFS). Default `local` in `.env.example` |
| `SMTP_HOST` | — | Outbound email host (optional) |

> The canonical node domain and the first administrator account are configured
> through the `/setup` page (stored in the `instance_settings` table), not via
> environment variables.

---

## Architecture

```text
Internet
    │
    ▼
Nginx :1111
    ├─ /api/*      ──▶  Go backend  :8080
    ├─ /uploads/*  ──▶  Go backend  :8080
    ├─ /go/*       ──▶  Go backend  :8080
    └─ /*          ──▶  SvelteKit   :3000
                              │
                              ▼
                        PostgreSQL  :5432
```

Projects on this server are provisioned manually by an administrator — there is no automated container spawning.

---

## License

[MIT](LICENSE)
