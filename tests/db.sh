#!/bin/sh
# Starts the PostgreSQL container and runs the Go tests against a temporary database in it.
set -eu
cd "$(dirname "$0")/.."
docker compose -f infra/compose/compose.yaml up -d --wait postgres
. infra/compose/.env
TEST_DATABASE_URL="postgres://vyracom:$POSTGRES_PASSWORD@127.0.0.1:5433/vyracom" go test -race "$@" ./...
