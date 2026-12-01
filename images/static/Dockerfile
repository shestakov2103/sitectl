# sitectl static site: Caddy without PHP, cron (supercronic), tools for shell and deploys.
# The site files are not in the image: /srv/sites/<slug>/www is mounted to /app.
#
# Build from the images/ folder: docker build -f static/Dockerfile images

ARG CADDY_VERSION=2.11.9

FROM caddy:${CADDY_VERSION}-alpine

ARG TARGETARCH
ARG SUPERCRONIC_VERSION=v0.2.51
ARG SUPERCRONIC_SHA1_AMD64=1692066e350a88ff4d7d6474fe3c7a6c41ec5e89
ARG SUPERCRONIC_SHA1_ARM64=9d4c2000493215a1898502b2fc2dada3e8ea8c7a

RUN apk add --no-cache tini bash less curl ca-certificates git openssh-sftp-server

RUN set -eu; \
	case "$TARGETARCH" in \
		amd64) sha1="$SUPERCRONIC_SHA1_AMD64" ;; \
		arm64) sha1="$SUPERCRONIC_SHA1_ARM64" ;; \
		*) echo "no supercronic for $TARGETARCH" >&2; exit 1 ;; \
	esac; \
	curl -fsSL -o /usr/local/bin/supercronic \
		"https://github.com/aptible/supercronic/releases/download/${SUPERCRONIC_VERSION}/supercronic-linux-${TARGETARCH}"; \
	echo "$sha1  /usr/local/bin/supercronic" | sha1sum -c -; \
	chmod +x /usr/local/bin/supercronic

COPY static/Caddyfile /etc/caddy/Caddyfile
COPY common/empty.caddy /etc/sitectl/empty.caddy
COPY common/sitectl-start /usr/local/bin/sitectl-start

# see php/Dockerfile: no file capabilities, writable Caddy state, the site user added at start, one sftp-server path
RUN set -eu; \
	apk add --no-cache --virtual .setcap libcap-setcap; \
	setcap -r /usr/bin/caddy 2>/dev/null || true; \
	apk del .setcap; \
	mkdir -p /data/caddy /config/caddy /home/site; \
	chmod -R a+rwX /data /config; \
	chmod 1777 /home/site; \
	chmod 666 /etc/passwd /etc/group; \
	ln -s /usr/lib/ssh/sftp-server /usr/local/bin/sitectl-sftp-server; \
	chmod +x /usr/local/bin/sitectl-start

ENV HOME=/home/site \
	TZ=UTC \
	SITECTL_WEBROOT=/app

# Traefik sends no traffic to a container until it is healthy: check often while starting, then every 30 s.
# The check does not call the site, so an error of the site code does not take it off the network.
HEALTHCHECK --interval=30s --timeout=3s --start-period=60s --start-interval=1s --retries=3 \
	CMD curl -fsS -o /dev/null http://127.0.0.1:8081/ || exit 1

WORKDIR /app
EXPOSE 8080

ENTRYPOINT ["tini", "-g", "--", "sitectl-start"]
CMD ["caddy", "run", "--config", "/etc/caddy/Caddyfile", "--adapter", "caddyfile"]
