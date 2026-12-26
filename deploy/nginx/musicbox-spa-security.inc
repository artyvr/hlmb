# Security headers for SPA HTML and static assets served directly by Nginx.
# Any location that declares its own add_header (e.g. Cache-Control) MUST include
# this file because Nginx add_header inheritance is all-or-nothing per level.
include /etc/nginx/snippets/musicbox-security-headers.inc;
add_header Content-Security-Policy "default-src 'self'; base-uri 'none'; object-src 'none'; frame-ancestors 'none'; form-action 'self'; img-src 'self' data: blob:; media-src 'self' blob: data:; font-src 'self' data:; style-src 'self' 'unsafe-inline'; script-src 'self'; connect-src 'self' ws: wss:; worker-src 'self' blob:; manifest-src 'self'" always;
