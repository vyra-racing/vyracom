# Operations

## Deploy on one server

1. Point a domain at a Linux server and open these ports:

   | Port | Use |
   |---|---|
   | 80, 443 TCP and 443 UDP | Web app, API and LiveKit signaling (`/rtc`) |
   | 7882 UDP | Voice |
   | 7881 TCP | Voice when UDP is blocked |
   | 3478 UDP | TURN |

2. In `infra/compose/.env` set `DOMAIN` to the domain and `NODE_IP` to the server's public IP address. Set each secret with `openssl rand -hex 32`.
3. Run `docker compose -f infra/compose/compose.yaml up -d --build --wait`. Caddy obtains the certificate.

Phones need a real domain and certificate: browsers only allow the microphone on HTTPS, and iOS is strict about self-signed certificates.

TURN over TLS on port 443 is not configured. It needs its own IP address or an L4 router, as section 12.1 of the architecture explains. Riders on networks that block everything except HTTPS cannot connect until it is added.

## Good to know

- **Restarting LiveKit drops every ride's audio.** Clients rejoin on their own. Restart it when nobody is riding.
- **Changing `APP_SECRET`** ends every guest session and invitation.
- **Rides close after 24 hours** and are deleted 30 days later, with their riders and audit events.
- **Migrations** run when the API starts. Add a new numbered file; never edit one that has been applied.
- **Metrics:** Prometheus format, internal network only, at `api:9090` and `livekit:6789`.
- **Logs** are JSON. Every API response has an `X-Request-Id` that matches its log line. Logs contain no names, invitations or IP addresses.
- **Backup:** `docker compose -f infra/compose/compose.yaml exec -T postgres pg_dump -U vyracom vyracom > backup.sql`
- **One API process only.** The join limit is counted in memory. Move it to Redis before adding replicas.

## Load testing

Not done yet. The 20 and 100 rider limits are enforced but not proven on any server size. LiveKit's CLI can simulate riders: `lk load-test --audio-publishers 4 --subscribers 96`.
