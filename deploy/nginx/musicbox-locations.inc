# Shared backend-facing locations. Include inside a server { ... } block that
# already sets root, client_max_body_size, server_tokens off, access_log, and:
#   include /etc/nginx/snippets/musicbox-resolver.inc;

# Reject raw path traversal attempts targeting /api/ before Nginx normalizes ../ out of the
# API namespace (e.g. /api/v1/covers/..%2f..%2fetc/passwd must be 400, never SPA index.html).
# $request_uri is used only in this server-context rewrite check, NEVER in access logs.
if ($request_uri ~* "^/api/[^?]*(\.\.|%2e%2e)") {
    return 400;
}

# Prometheus metrics are intentionally NOT exposed through public Nginx.
# Scrape them inside the internal network (see docs/deployment/README.md).
location = /metrics {
    access_log off;
    include /etc/nginx/snippets/musicbox-spa-security.inc;
    return 404;
}
location ^~ /metrics/ {
    access_log off;
    include /etc/nginx/snippets/musicbox-spa-security.inc;
    return 404;
}

# Liveness / readiness proxied for health checks and load balancers.
location = /healthz {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_read_timeout 10s;
    proxy_send_timeout 10s;
    access_log off;
}

location = /readyz {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_read_timeout 10s;
    proxy_send_timeout 10s;
    access_log off;
}

# Long-lived WebSocket connection (never buffered).
location = /api/v1/ws {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_buffering off;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
    access_log off;
}

# Audio streams (both canonical routes, GET + HEAD) — never buffered, hours-long
# reads, Range / If-Range forwarded by musicbox-proxy-common.inc.
location ~ ^/api/v1/(stream/[^/]+|tracks/[^/]+/stream)$ {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_buffering off;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
    access_log off;
}

# Library scans can legitimately run far longer than ordinary JSON requests.
location = /api/v1/admin/library/scan {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_read_timeout 3600s;
    proxy_send_timeout 3600s;
    access_log /var/log/nginx/access.log musicbox_safe;
}

# Local client package downloads (APK/ZIP/DEB): buffered by Nginx so the backend
# handler finishes immediately even on slow client links, then served by Nginx.
location ^~ /api/v1/client-downloads/files/ {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_buffering on;
    proxy_buffers 16 16k;
    proxy_buffer_size 32k;
    proxy_busy_buffers_size 32k;
    proxy_max_temp_file_size 1024m;
    proxy_read_timeout 600s;
    proxy_send_timeout 600s;
    access_log /var/log/nginx/access.log musicbox_safe;
}

# All other REST endpoints (backend applies its own 60s JSON timeout and 1 MiB
# JSON body limit; Nginx body cap is 2m to fit 1 MiB + JSON overhead).
# Response buffering ON for JSON API (small responses leave backend immediately;
# streaming/WS routes above set proxy_buffering off explicitly).
location /api/ {
    include /etc/nginx/snippets/musicbox-proxy-common.inc;
    proxy_buffering on;
    proxy_buffers 16 16k;
    proxy_buffer_size 32k;
    proxy_busy_buffers_size 32k;
    proxy_read_timeout 300s;
    proxy_send_timeout 300s;
    access_log /var/log/nginx/access.log musicbox_safe;
}
