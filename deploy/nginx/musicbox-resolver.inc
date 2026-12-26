# Default container DNS resolver (Docker embedded DNS).
# At container start, /docker-entrypoint.d/11-musicbox-resolver.sh rewrites this
# snippet from /etc/resolv.conf so it works on Docker (127.0.0.11) AND Podman
# networks (aardvark-dns gateway IP) alike. valid=10s lets Nginx pick up backend
# container IP changes without restarting the web container.
resolver 127.0.0.11 valid=10s ipv6=off;
