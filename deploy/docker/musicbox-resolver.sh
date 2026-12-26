#!/bin/sh
# Runs before Nginx starts (official nginx image /docker-entrypoint.d hook).
# Writes resolver addresses from the container's live /etc/resolv.conf so that
# variable proxy_pass works with Docker embedded DNS (127.0.0.11) as well as
# Podman aardvark-dns (gateway IP), and re-resolves backend IPs every 10s.
set -eu

RESOLVERS=$(awk '
    $1 == "nameserver" && $2 != "" {
        ip = $2
        if (index(ip, ":") > 0 && ip !~ /^\[/) ip = "[" ip "]"
        out = out (out == "" ? "" : " ") ip
    }
    END { print out }
' /etc/resolv.conf 2>/dev/null || true)

if [ -z "$RESOLVERS" ]; then
    RESOLVERS="127.0.0.11"
fi

# Write atomically so a concurrent nginx reload never reads a half-written file.
TMP_FILE="/etc/nginx/snippets/.musicbox-resolver.inc.$$"
printf 'resolver %s valid=10s ipv6=off;\n' "$RESOLVERS" > "$TMP_FILE"
mv -f "$TMP_FILE" /etc/nginx/snippets/musicbox-resolver.inc
exit 0
