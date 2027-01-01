# Versions
# https://hub.docker.com/r/serversideup/php/tags?name=8.4-fpm-nginx-alpine
ARG BASE_IMAGE=docker.io/serversideup/php:8.4-fpm-nginx-alpine-v5.2.8@sha256:b8572296e25c99c7077835021d6bababd03662a87dbce7c9d78e57200df4f444
ARG DISTRO=alpine-3.24
# https://hub.docker.com/r/peakimages/cloudflared/tags
ARG CLOUDFLARED_IMAGE=docker.io/peakimages/cloudflared:2026.12.2-v0.2.3@sha256:2dd86a5eea486e49e5c8f349534e1bbd7c29328325d79027a2fa24cc9370bf53
# https://www.postgresql.org/support/versioning/
# Note: We are using version 18 of the postgres client (while still using postgres 15 for the postgres server) as version 15 has been removed from Alpine 3.23+ https://pkgs.alpinelinux.org/packages?name=postgresql*-client&branch=v3.23&repo=&arch=x86_64&origin=&flagged=&maintainer=
ARG POSTGRES_VERSION=18
# https://nginx.org/en/linux_packages.html
ARG NGINX_VERSION=1.31.11-r1
# https://hub.docker.com/r/peakimages/aube/tags?name=node26
ARG AUBE_IMAGE=docker.io/peakimages/aube:2.12.1-node26-v0.2.2@sha256:2dd2c71460a384e72090db6ca8b5f9b238b4c4d1039875b2edc273e7ee551772
# https://pecl.php.net/package/uv
ARG PHP_UV_VERSION=0.3.1
# Flux, the Node connection broker (decision 0021). Pin a published ghcr.io/coollabsio/flux tag with its multi-arch digest:
# docker buildx imagetools inspect ghcr.io/coollabsio/flux:<tag> --format '{{json .Manifest.Digest}}'
ARG FLUX_IMAGE=ghcr.io/coollabsio/flux:1.2.8@sha256:c327013b5506f994c2136a8b988f2a52133b0af444dc807cb2231b2351b5c449

# =================================================================
# Terminal dependencies (match the development Node.js ABI and libc)
# =================================================================
FROM ${AUBE_IMAGE} AS terminal-dependencies

RUN apk add --no-cache make g++ python3
WORKDIR /terminal
COPY package.json aube-lock.yaml aube-workspace.yaml ./
RUN --mount=type=cache,target=/root/.local/share/aube \
    aube install --prod --frozen-lockfile
COPY docker/coolify-terminal/terminal-server.js /terminal/terminal-server.js
COPY docker/coolify-terminal/terminal-utils.js /terminal/terminal-utils.js

# =================================================================
# Get MinIO client
# =================================================================
FROM ghcr.io/coollabsio/mx:0.2.1 AS minio-client

# =================================================================
# Get cloudflared
# =================================================================
FROM ${FLUX_IMAGE} AS flux

FROM ${CLOUDFLARED_IMAGE} AS cloudflared

# =================================================================
# Development image, for both runtimes
# =================================================================
FROM ${BASE_IMAGE} AS development

ARG USER_ID
ARG GROUP_ID
ARG TARGETARCH
ARG POSTGRES_VERSION
ARG NGINX_VERSION
ARG PHP_UV_VERSION

WORKDIR /var/www/html

# The base image stops with SIGQUIT, but s6-overlay only shuts down on SIGTERM
STOPSIGNAL SIGTERM

USER root

# Install patched Nginx from the official nginx.org Alpine repository
# nginx.org no longer serves this key for download; it still signs the Alpine packages.
COPY docker/nginx/nginx_signing.rsa.pub /etc/apk/keys/nginx_signing.rsa.pub
RUN set -eux; \
    apk add --no-cache ca-certificates curl; \
    NGINX_ALPINE_VERSION="$(egrep -o '^[0-9]+\.[0-9]+' /etc/alpine-release)"; \
    NGINX_REPOSITORY="https://nginx.org/packages/mainline/alpine/v${NGINX_ALPINE_VERSION}/main"; \
    sed -i 's|http://nginx.org/packages|https://nginx.org/packages|g' /etc/apk/repositories; \
    grep -qxF "@nginx ${NGINX_REPOSITORY}" /etc/apk/repositories || echo "@nginx ${NGINX_REPOSITORY}" >> /etc/apk/repositories; \
    apk add --no-cache --upgrade "nginx@nginx=${NGINX_VERSION}"; \
    rm -f /etc/nginx/nginx.conf /etc/nginx/conf.d/default.conf; \
    nginx -v

RUN docker-php-serversideup-set-id www-data $USER_ID:$GROUP_ID && \
    docker-php-serversideup-set-file-permissions --owner $USER_ID:$GROUP_ID --service nginx

# Install PostgreSQL repository and keys
RUN apk upgrade --no-cache && \
    apk add --no-cache gnupg && \
    mkdir -p /usr/share/keyrings && \
    curl -fSsL https://www.postgresql.org/media/keys/ACCC4CF8.asc | gpg --dearmor > /usr/share/keyrings/postgresql.gpg


# Install system dependencies
RUN apk add --no-cache \
    postgresql${POSTGRES_VERSION}-client \
    libstdc++ \
    libatomic \
    openssh-client \
    openssl \
    git \
    git-lfs \
    jq \
    lsof \
    procps \
    vim

# OpenSSH 10.6 for ML-DSA keys, until the base image uses Alpine 3.25
RUN echo "@v3.25 https://dl-cdn.alpinelinux.org/alpine/v3.25/main" >> /etc/apk/repositories && \
    apk add --no-cache --upgrade openssh-client-default@v3.25 openssh-keygen@v3.25

# Install PHP extensions
# uv: Reverb uses an ext-uv event loop instead of stream_select(), which fails at 1024 open files (FD_SETSIZE)
RUN install-php-extensions gd sockets uv-${PHP_UV_VERSION}

# Configure shell aliases
RUN echo "alias ll='ls -al'" >> /etc/profile && \
    echo "alias a='php artisan'" >> /etc/profile && \
    echo "alias logs='tail -F storage/logs/laravel-\$(date -u +%F).log'" >> /etc/profile

# Install cloudflared, used by SSH connections through Cloudflare Tunnel
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared

# Configure PHP
COPY docker/development/etc/php/conf.d/zzz-custom-php.ini /usr/local/etc/php/conf.d/zzz-custom-php.ini
COPY docker/production/etc/php-fpm.d/zzzz-coolify-listen.conf /usr/local/etc/php-fpm.d/zzzz-coolify-listen.conf
ENV PHP_OPCACHE_ENABLE=0

# Install terminal WebSocket server dependencies
COPY --from=terminal-dependencies /usr/local/bin/node /usr/local/bin/node
COPY --from=terminal-dependencies --chown=www-data:www-data /terminal /terminal

# Configure the Nginx site of the base image
ENV NGINX_CLIENT_MAX_BODY_SIZE=2048M
ENV NGINX_FASTCGI_BUFFERS="16 16k"
ENV NGINX_FASTCGI_BUFFER_SIZE=32k
ENV TRUSTED_PROXY=off

# Configure Nginx and S6 overlay
COPY docker/development/etc/nginx/conf.d/custom.conf /etc/nginx/conf.d/custom.conf
COPY docker/production/etc/nginx/server-opts.d/coolify.conf /etc/nginx/server-opts.d/coolify.conf
# Drop HSTS, which would force HTTPS on every subdomain of the dashboard domain, and the
# year-long caching of static files, which keeps files without a hash in their name stale after an upgrade
RUN sed -i '/Strict-Transport-Security/d' /etc/nginx/server-opts.d/security.conf && \
    rm /etc/nginx/server-opts.d/performance.conf
COPY --chmod=755 docker/development/etc/s6-overlay/ /etc/s6-overlay/

RUN mkdir -p /etc/nginx/conf.d && \
    chown -R www-data:www-data /etc/nginx && \
    chmod -R 755 /etc/nginx

# Install MinIO client
COPY --from=minio-client /usr/bin/mc /usr/bin/mc
RUN chmod +x /usr/bin/mc

# Flux (s6 service flux). To test a local build, scripts/node-e2e --build mounts its binary and sets FLUX_BINARY.
COPY --from=flux /usr/local/bin/flux /usr/local/bin/flux
RUN install -d -o www-data -g www-data -m 0700 /data/coolify/flux

ARG BASE_IMAGE
ARG DISTRO
ARG COOLIFY_VERSION
ARG CREATED
ARG GIT_SHA

LABEL org.opencontainers.image.title="Coolify Development" \
    org.opencontainers.image.description="The development image of Coolify, it runs the checkout that Docker Compose mounts into it." \
    org.opencontainers.image.version="${COOLIFY_VERSION}" \
    org.opencontainers.image.revision="${GIT_SHA}" \
    org.opencontainers.image.created="${CREATED}" \
    org.opencontainers.image.licenses="Apache-2.0" \
    org.opencontainers.image.authors="coolLabs" \
    org.opencontainers.image.vendor="coolLabs" \
    org.opencontainers.image.url="https://coolify.io" \
    org.opencontainers.image.documentation="https://github.com/coollabsio/coolify/blob/main/CONTRIBUTING.md" \
    org.opencontainers.image.source="https://github.com/coollabsio/coolify" \
    org.opencontainers.image.base.name="${BASE_IMAGE%@*}" \
    org.opencontainers.image.base.digest="${BASE_IMAGE#*@}" \
    io.coolify.image.version="${COOLIFY_VERSION}" \
    io.coolify.image.distro="${DISTRO}" \
    io.coolify.image.variant="development" \
    io.coolify.image.flavor="" \
    io.coolify.image.shell="busybox" \
    io.coolify.image.package-manager="apk"

# Stay as root for s6 init so bind-mounted workspaces work even when the host
# tree is root-owned (CI, Jean, rootful Docker). PHP-FPM/nginx still run as
# www-data via their service configs. Do NOT set USER www-data here — that
# makes init-setup (composer install) fail with "vendor could not be created".
USER root

# The Go toolchain for docker/development/go/start.sh. BuildKit skips this stage without --target go.
FROM development AS go
COPY --from=docker.io/library/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa /usr/local/go /usr/local/go
ENV PATH="/usr/local/go/bin:${PATH}"

# Keep the PHP image as the default.
FROM development
