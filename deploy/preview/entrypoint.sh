#!/bin/sh
# Acceptance-preview entrypoint.
#
# Starts an isolated Hub on a throwaway data directory. If the data directory
# is empty and the selected fixture ships a snapshot, the snapshot is restored
# first (SQLite DB + file state), so the preview boots with mock data and a
# pinned boss token. The production data directory is never mounted here.
set -eu

DATA="${PREVIEW_DATA_DIR:-/data}"
SCENARIO="${PREVIEW_SCENARIO:-demo}"
FIXTURE_ROOT="${PREVIEW_FIXTURE_DIR:-/fixtures}"
FIXTURE="$FIXTURE_ROOT/$SCENARIO"
PORT="${PREVIEW_HUB_PORT:-4517}"
PUBLIC_URL="${PREVIEW_PUBLIC_URL:-}"

mkdir -p "$DATA"

if [ -z "$(ls -A "$DATA" 2>/dev/null)" ]; then
  if [ -f "$FIXTURE/data.tar.gz" ]; then
    echo "preview: restoring fixture '$SCENARIO' into $DATA"
    tar -xzf "$FIXTURE/data.tar.gz" -C "$DATA"
  else
    echo "preview: no fixture snapshot for '$SCENARIO'; starting with empty data"
  fi
fi

# Instance settings are owned by the preview, not by the snapshot: listen on
# the container interface, advertise the public preview origin, and keep the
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

# The fixture's boss token is fixed per scenario; publish it for preview.sh.
if [ -f "$FIXTURE/token" ]; then
  cp "$FIXTURE/token" "$DATA/.preview-token"
fi

exec agent-groups hub --data-dir "$DATA" --host 0.0.0.0 --port "$PORT" --public-url "$PUBLIC_URL"
