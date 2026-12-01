# sitectl PHP site: FrankenPHP (Caddy + PHP) in classic mode, cron (supercronic), tools for shell and deploys.
# The site files are not in the image: /srv/sites/<slug>/www is mounted to /app.
#
# Build from the images/ folder: docker build -f php/Dockerfile --build-arg PHP_VERSION=8.4 images

ARG PHP_VERSION=8.4
ARG FRANKENPHP_VERSION=1.14
ARG COMPOSER_VERSION=2.9

FROM composer:${COMPOSER_VERSION} AS composer

FROM dunglas/frankenphp:${FRANKENPHP_VERSION}-php${PHP_VERSION}

ARG TARGETARCH
ARG SUPERCRONIC_VERSION=v0.2.51
ARG SUPERCRONIC_SHA1_AMD64=1692066e350a88ff4d7d6474fe3c7a6c41ec5e89
ARG SUPERCRONIC_SHA1_ARM64=9d4c2000493215a1898502b2fc2dada3e8ea8c7a

# tini: PID 1; git, openssh-client, unzip: composer and deploys (git over SSH with the deploy key);
# openssh-sftp-server: SFTP into the container; msmtp: mail()
RUN apt-get update \
	&& apt-get install -y --no-install-recommends \
		tini bash less curl ca-certificates git openssh-client unzip openssh-sftp-server msmtp libcap2-bin \
	&& rm -rf /var/lib/apt/lists/*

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

RUN install-php-extensions mysqli pdo_mysql gd intl zip opcache bcmath exif soap redis

COPY --from=composer /usr/bin/composer /usr/local/bin/composer

RUN cp "$PHP_INI_DIR/php.ini-production" "$PHP_INI_DIR/php.ini"
COPY php/sitectl.ini $PHP_INI_DIR/conf.d/zz-sitectl.ini
COPY php/Caddyfile /etc/frankenphp/Caddyfile
COPY common/empty.caddy /etc/sitectl/empty.caddy
COPY common/sitectl-start /usr/local/bin/sitectl-start

# - file capabilities of frankenphp would make it fail to start with cap_drop: ALL; the site listens on 8080
# - Caddy keeps its state in /data and /config, the container runs as the owner of the site files
# - /etc/passwd and /etc/group: sitectl-start adds the user of the site (its uid is chosen by the server)
# - one path to sftp-server for every sitectl image
RUN set -eu; \
	setcap -r /usr/local/bin/frankenphp 2>/dev/null || true; \
	mkdir -p /data/caddy /config/caddy /home/site; \
	chmod -R a+rwX /data /config; \
	chmod 1777 /home/site; \
	chmod 666 /etc/passwd /etc/group; \
	ln -s /usr/lib/openssh/sftp-server /usr/local/bin/sitectl-sftp-server; \
	chmod +x /usr/local/bin/sitectl-start

# .config/php.ini (and any *.ini of .config/) of the site is read after the image settings
ENV PHP_INI_SCAN_DIR=":/app/.config" \
	HOME=/home/site \
	TZ=UTC \
	SITECTL_WEBROOT=/app \
	COMPOSER_HOME=/home/site/.composer

# Traefik sends no traffic to a container until it is healthy: check often while starting, then every 30 s.
# The check does not call the site, so an error of the site code does not take it off the network.
HEALTHCHECK --interval=30s --timeout=3s --start-period=60s --start-interval=1s --retries=3 \
	CMD curl -fsS -o /dev/null http://127.0.0.1:8081/ || exit 1

WORKDIR /app
EXPOSE 8080

ENTRYPOINT ["tini", "-g", "--", "sitectl-start"]
CMD ["frankenphp", "run", "--config", "/etc/frankenphp/Caddyfile", "--adapter", "caddyfile"]
