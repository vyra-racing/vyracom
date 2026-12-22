FROM node:26-alpine AS web
WORKDIR /src
RUN npm install -g pnpm@10
COPY apps/web/package.json apps/web/pnpm-lock.yaml apps/web/pnpm-workspace.yaml* ./
RUN pnpm install --frozen-lockfile
COPY apps/web .
ARG VITE_SENTRY_DSN VITE_SENTRY_ENVIRONMENT VITE_SENTRY_RELEASE
# With a token the build uploads source maps to Sentry. Without one it skips them.
RUN --mount=type=secret,id=sentry_auth_token,env=SENTRY_AUTH_TOKEN pnpm build \
	&& find build -name '*.map' -delete # copied before the upload plugin removes its own

FROM caddy:2-alpine
COPY infra/proxy/Caddyfile /etc/caddy/Caddyfile
COPY --from=web /src/build /srv
