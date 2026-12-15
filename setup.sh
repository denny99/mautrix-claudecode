#!/usr/bin/env bash
# One-time setup of the Claude Code bridge next to an existing Synapse + Postgres in Docker.
# Run on the server as a user in the docker group (no sudo needed), AFTER `docker compose build claudecode-bridge`.
# Refuses to run twice (stops if a config already exists).
#
# Creates: database and role `claudecode` in Postgres, <DATA_ROOT>/claudecode/{config.yaml,registration.yaml,api-token}
# (owned by UID 1337, mode 600), <DATA_ROOT>/synapse/appservices/claudecode.yaml and an entry in homeserver.yaml.
# Secrets (database password, API token, double-puppet token) only move from file to file; nothing is printed.
# Synapse is NOT restarted; do that yourself afterwards.
#
# Environment:
#   MATRIX_USER         required, whose sessions the API carries, e.g. @alice:example.com
#   HS_DOMAIN           server name (default: the part of MATRIX_USER after ':')
#   DATA_ROOT           folder holding claudecode/ and synapse/ (default: ./data)
#   HOMESERVER_URL      Synapse as the bridge reaches it (default: http://synapse:8008)
#   BRIDGE_HOST         the bridge as Synapse reaches it (default: claudecode-bridge)
#   POSTGRES_CONTAINER  Postgres container (default: matrix-postgres), POSTGRES_ADMIN its superuser (default: synapse)
#   SYNAPSE_UID         owner of Synapse's files (default: 991)
#   APPSERVICE_DIR      where Synapse sees its appservice files (default: /data/appservices)
#   DOUBLE_PUPPET_FROM  optional: config.yaml of another bridgev2 bridge to copy double_puppet.secrets and the
#                       encryption settings from (else set double_puppet.secrets by hand, see README)
#   IMAGE               bridge image (default: local/claudecode-bridge:0.1.0)
set -euo pipefail

: "${MATRIX_USER:?set MATRIX_USER, e.g. MATRIX_USER=@alice:example.com}"
HS_DOMAIN=${HS_DOMAIN:-${MATRIX_USER#*:}}
DATA_ROOT=$(cd "${DATA_ROOT:-./data}" && pwd)
HOMESERVER_URL=${HOMESERVER_URL:-http://synapse:8008}
BRIDGE_HOST=${BRIDGE_HOST:-claudecode-bridge}
POSTGRES_CONTAINER=${POSTGRES_CONTAINER:-matrix-postgres}
POSTGRES_ADMIN=${POSTGRES_ADMIN:-synapse}
SYNAPSE_UID=${SYNAPSE_UID:-991}
APPSERVICE_DIR=${APPSERVICE_DIR:-/data/appservices}
DOUBLE_PUPPET_FROM=${DOUBLE_PUPPET_FROM:-}
IMAGE=${IMAGE:-local/claudecode-bridge:0.1.0}

docker image inspect "$IMAGE" >/dev/null || { echo "$IMAGE is missing: run docker compose build claudecode-bridge first" >&2; exit 1; }
if docker run --rm -v "$DATA_ROOT":/m:ro alpine:latest test -e /m/claudecode/config.yaml; then
  echo "$DATA_ROOT/claudecode/config.yaml already exists, nothing changed." >&2
  exit 1
fi

W=$(mktemp -d)
trap 'rm -rf "$W"' EXIT
chmod 700 "$W"

echo "== Example config"
docker run --rm --user "$(id -u)" -v "$W":/data "$IMAGE" -c /data/config.yaml -e >/dev/null

echo "== Secrets"
head -c 24 /dev/urandom | base64 | tr -d '/+=\n' | head -c 32 > "$W/db.pw"
# API token for the mod: 43 letters and digits.
head -c 48 /dev/urandom | base64 | tr -d '/+=\n' | head -c 43 > "$W/api-token"
if [[ -n "$DOUBLE_PUPPET_FROM" ]]; then
  docker run --rm -v "$(dirname "$DOUBLE_PUPPET_FROM")":/d:ro alpine:latest cat "/d/$(basename "$DOUBLE_PUPPET_FROM")" > "$W/other.yaml"
fi

echo "== Config"
python3 - "$W" "$MATRIX_USER" "$HS_DOMAIN" "$HOMESERVER_URL" "$BRIDGE_HOST" <<'PY'
import sys, yaml, pathlib
w = pathlib.Path(sys.argv[1])
user, domain, hs_url, host = sys.argv[2:6]
cfg = yaml.safe_load((w / "config.yaml").read_text())
pw = (w / "db.pw").read_text().strip()

cfg["homeserver"]["address"] = hs_url
cfg["homeserver"]["domain"] = domain
a = cfg["appservice"]
a["address"] = f"http://{host}:29342"
a["hostname"] = "0.0.0.0"
a["port"] = 29342
a["id"] = "claudecode"
a["bot"]["username"] = "claudecodebot"
a["bot"]["displayname"] = "Claude Code bridge bot"
a["username_template"] = "claudecode_{{.}}"
cfg["matrix"]["federate_rooms"] = False
cfg["database"]["type"] = "postgres"
cfg["database"]["uri"] = f"postgres://claudecode:{pw}@matrix-postgres/claudecode?sslmode=disable"
cfg["bridge"]["permissions"] = {domain: "user", user: "admin"}
cfg["bridge"]["private_chat_portal_meta"] = True
other = w / "other.yaml"
if other.exists():
    o = yaml.safe_load(other.read_text())
    for k in ("allow", "default", "require", "appservice", "allow_key_sharing"):
        if k in o.get("encryption", {}):
            cfg["encryption"][k] = o["encryption"][k]
    cfg["double_puppet"]["secrets"] = o.get("double_puppet", {}).get("secrets", {})
    other.unlink()
cfg["double_puppet"]["allow_discovery"] = False
n = cfg["network"]
n["matrix_user"] = user
n["api"]["listen"] = "0.0.0.0:29343"
n["api"]["token_file"] = "/data/api-token"
(w / "config.yaml").write_text(yaml.safe_dump(cfg, sort_keys=False, allow_unicode=True))
print("  ok (sessions for %s)" % user)
PY
if [[ "$POSTGRES_CONTAINER" != "matrix-postgres" ]]; then
  sed -i "s#@matrix-postgres/#@${POSTGRES_CONTAINER}/#" "$W/config.yaml"
fi

echo "== Registration"
docker run --rm --user "$(id -u)" -v "$W":/data "$IMAGE" -c /data/config.yaml -r /data/registration.yaml -g >/dev/null

echo "== Database claudecode"
# Password via stdin, not on the command line (would show in ps). It is letters and digits only.
{ printf "\\\\set pw '%s'\n" "$(cat "$W/db.pw")"
  printf '%s\n' "CREATE ROLE claudecode LOGIN PASSWORD :'pw';" "CREATE DATABASE claudecode OWNER claudecode;"
} | docker exec -i "$POSTGRES_CONTAINER" psql -q -U "$POSTGRES_ADMIN" -d postgres -v ON_ERROR_STOP=1
rm -f "$W/db.pw"

echo "== Files"
docker run --rm -e SUID="$SYNAPSE_UID" -e ASDIR="$APPSERVICE_DIR" -v "$W":/w:ro -v "$DATA_ROOT":/m alpine:latest sh -euc '
  mkdir -p /m/claudecode /m/synapse/appservices
  cp /w/config.yaml /w/registration.yaml /w/api-token /m/claudecode/
  chown -R 1337:1337 /m/claudecode && chmod 700 /m/claudecode && chmod 600 /m/claudecode/*
  cp /w/registration.yaml /m/synapse/appservices/claudecode.yaml
  chown "$SUID:$SUID" /m/synapse/appservices/claudecode.yaml && chmod 600 /m/synapse/appservices/claudecode.yaml
  entry="  - $ASDIR/claudecode.yaml"
  if grep -qF "$entry" /m/synapse/homeserver.yaml; then exit 0; fi
  last=$(grep -n "^  - .*\.yaml\$" /m/synapse/homeserver.yaml | awk -F: "\$0 ~ /appservices/ {n=\$1} END {print n}")
  if [ -z "$last" ]; then
    echo "!! No app_service_config_files list found: add \"$entry\" under app_service_config_files yourself." >&2
    exit 0
  fi
  sed -i "${last}a\\$entry" /m/synapse/homeserver.yaml
  echo "  homeserver.yaml: $entry"
'

cat <<MSG
Done. Next:
  1. restart Synapse (docker restart synapse)
  2. docker compose up -d claudecode-bridge
  3. copy the API token to the Mac without printing it, on the Mac:
     ssh <server> 'docker run --rm -v $DATA_ROOT/claudecode:/d:ro alpine:latest cat /d/api-token' | pbcopy
MSG
