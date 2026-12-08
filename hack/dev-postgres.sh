#!/usr/bin/env bash
# Starts (or reuses) a local PostgreSQL for k12r development.
set -euo pipefail

NAME=k12r-postgres
if docker ps -a --format '{{.Names}}' | grep -qx "$NAME"; then
  docker start "$NAME" >/dev/null
else
  docker run -d --name "$NAME" \
    -e POSTGRES_USER=k12r -e POSTGRES_PASSWORD=k12r -e POSTGRES_DB=k12r \
    -p 5432:5432 postgres:17-alpine >/dev/null
fi
echo "export K12R_DATABASE_URL='postgres://k12r:k12r@localhost:5432/k12r?sslmode=disable'"
