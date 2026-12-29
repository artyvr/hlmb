# Shared reverse-proxy settings for backend routes.
# Using a variable in proxy_pass defers DNS lookup to request time via resolver
# (server-level include of musicbox-resolver.inc). Because $musicbox_backend has
# NO URI part, Nginx forwards the original request URI and query string intact.
set $musicbox_backend http://backend:8080;
proxy_pass $musicbox_backend;

proxy_http_version 1.1;
# $http_host keeps a non-default port (e.g. localhost:18089) so browser WS Origin
# host:port matches the Host header seen by backend same-origin checks.
proxy_set_header Host $http_host;
proxy_set_header X-Forwarded-Host $http_host;
proxy_set_header X-Forwarded-Proto $scheme;
proxy_set_header X-Real-IP $remote_addr;
proxy_set_header X-Forwarded-For $proxy_add_x_forwarded_for;
proxy_set_header Range $http_range;
proxy_set_header If-Range $http_if_range;
proxy_set_header Upgrade $http_upgrade;
proxy_set_header Connection $connection_upgrade;

# proxy_buffering is set per location (off for WS/streams, on for buffered REST/files).
proxy_request_buffering off;
proxy_next_upstream error timeout;
proxy_next_upstream_tries 2;

# Replace (not duplicate) upstream headers that Nginx also sets below. Upstream
# Content-Security-Policy (default-src 'none'), Cross-Origin-Resource-Policy
# (cross-origin on covers) and Strict-Transport-Security pass through unchanged.
# Having location-level add_header here also prevents server-level SPA CSP/HSTS
# add_header directives from being inherited by proxied API responses.
proxy_hide_header X-Content-Type-Options;
proxy_hide_header X-Frame-Options;
proxy_hide_header Referrer-Policy;
proxy_hide_header Permissions-Policy;
include /etc/nginx/snippets/musicbox-security-headers.inc;
