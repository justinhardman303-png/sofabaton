#!/bin/sh
# Starts sbx serve with the app's options (/data/options.json).
set -e
opts=/data/options.json
hub=$(jq -r '.hub // ""' "$opts")
lan=$(jq -r '.lan_access // false' "$opts")
idle=$(jq -r '.idle_seconds // 30' "$opts")

set -- serve -listen :8767 -config /data/serve.json -idle "${idle}s" -v
if [ -n "$hub" ]; then
  set -- "$@" -hub "$hub"
fi
if [ "$lan" != "true" ]; then
  # Only Home Assistant's ingress proxy (and the Supervisor's watchdog).
  set -- "$@" -allow 172.30.32.0/23,127.0.0.1/32
fi
echo "starting sbx $*"
exec /usr/local/bin/sbx "$@"
