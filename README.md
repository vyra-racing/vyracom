# vyracom

Browser based intercom for moto riders using any type of intercom.

Each rider pairs their own headset with their phone and joins a shared voice ride from a link, QR code or short code. The design is in [docs/Architecture.md](docs/Architecture.md).

**Status: prototype.** Voice on a locked phone has not been tested on real devices. See [docs/device-matrix.md](docs/device-matrix.md) before relying on it.

## Run it

You need Docker. Copy `infra/compose/.env.example` to `infra/compose/.env`, fill in the secrets, then:

```sh
docker compose -f infra/compose/compose.yaml up -d --build --wait
```

Open https://localhost and accept the local certificate. To use phones, see [docs/operations.md](docs/operations.md).

## Test it

```sh
tests/db.sh                                # Go tests, against a temporary database in the PostgreSQL container
cd apps/web && pnpm install && pnpm check  # types
pnpm exec playwright install chromium      # once
pnpm test:e2e                              # real voice between browsers, needs the stack running
```

The browser tests restart the LiveKit container, so do not run them against a server people are using.

## Layout

| Path | Contents |
|---|---|
| `apps/web` | SvelteKit app, and the browser tests |
| `services/api` | Go control plane: rooms, invitations, moderation, tokens |
| `migrations` | PostgreSQL schema, applied when the API starts |
| `infra` | Compose stack, LiveKit and Caddy configuration |
