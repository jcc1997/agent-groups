#!/bin/sh
# Acceptance-preview entrypoint.
#
# Starts an isolated Hub on the preview's data directory. Every `up` wipes that
# directory first, so the Hub starts empty and creates a random boss token on
# first run, printing its one-time access URL to the logs; preview.sh reads the
# token from there. The production data directory is never mounted here.
set -eu

DATA="${PREVIEW_DATA_DIR:-/data}"
PORT="${PREVIEW_HUB_PORT:-4517}"
PUBLIC_URL="${PREVIEW_PUBLIC_URL:-}"

mkdir -p "$DATA"

# Instance settings are owned by the preview, not by the Hub: listen on the
# container interface, advertise the public preview origin, and keep the
# instance quiet (no autogit/observability churn on a preview box).
cat > "$DATA/config.toml" <<EOF
[server]
host = "0.0.0.0"
port = $PORT
public_url = "$PUBLIC_URL"

[obs]
enabled = false

[autogit]
enabled = false
EOF

exec agent-groups hub --data-dir "$DATA" --host 0.0.0.0 --port "$PORT" --public-url "$PUBLIC_URL"
