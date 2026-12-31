#!/bin/bash
# Checks an installed package: both services answer, login works, a password change reaches Icecast.
# usage: smoke-test.sh <admin password>
set -euo pipefail
pw=$1
api=https://127.0.0.1:8008/api
jar=$(mktemp)
c() { curl -sSk --fail-with-body --max-time 15 -b "$jar" -c "$jar" -H 'X-Panel: 1' -H 'Content-Type: application/json' "$@"; }
code() { curl -s -o /dev/null -w '%{http_code}' --max-time 10 "$@"; }

for i in $(seq 30); do [ "$(code http://127.0.0.1:8000/status.xsl)" = 200 ] && [ "$(code -k https://127.0.0.1:8008/)" = 200 ] && break; sleep 1; done
curl -s http://127.0.0.1:8000/ | grep -q 'Powered by'
[ "$(code http://127.0.0.1:8000/assets/js/public.js)" = 200 ]
# The players use modules, which browsers only run with the right type.
[ "$(code http://127.0.0.1:8000/player.html?mount=/x)" = 200 ]
curl -s -o /dev/null -w '%{content_type}' http://127.0.0.1:8000/assets/js/player.js | grep -q javascript
curl -s -o /dev/null -w '%{content_type}' http://127.0.0.1:8000/assets/js/live-audio.js | grep -q javascript
[ "$(code -k $api/overview)" = 401 ]
c "$api/login" -d "{\"user\":\"admin\",\"password\":\"$pw\"}"
c "$api/overview" | grep -q '"online":true'
c "$api/info"; echo
new="smoke-Test-$RANDOM-abc"
c -X PUT "$api/passwords" -d "{\"kind\":\"admin\",\"password\":\"$new\",\"currentPassword\":\"$pw\"}"
sleep 2
[ "$(code -u "admin:$new" http://127.0.0.1:8000/admin/stats)" = 200 ]
[ "$(code -u "admin:$pw" http://127.0.0.1:8000/admin/stats)" = 401 ]
c "$api/overview" | grep -q '"online":true'
echo "smoke test passed"
