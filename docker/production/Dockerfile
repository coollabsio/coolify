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
# https://hub.docker.com/_/alpine
ARG ALPINE_IMAGE=docker.io/library/alpine:3.24@sha256:f59abe656b692d901e184be3445e084786602108599d2a51d229c0f5a48c71bf
# https://pecl.php.net/package/uv
ARG PHP_UV_VERSION=0.3.1
# Flux, the Node connection broker (decision 0021). Pin a published ghcr.io/coollabsio/flux tag with its multi-arch digest:
# docker buildx imagetools inspect ghcr.io/coollabsio/flux:<tag> --format '{{json .Manifest.Digest}}'
ARG FLUX_IMAGE=ghcr.io/coollabsio/flux:1.2.7@sha256:ea9c85ca5467b29b0ddff36447631c9374cbae391769718da0948ea77e30b9f3

# Add user/group
ARG USER_ID=9999
ARG GROUP_ID=9999

# Set by the build workflow
ARG COOLIFY_VERSION
ARG SOURCE_DATE_EPOCH
ARG CREATED
ARG GIT_SHA

# =================================================================
# Stage 1: Composer dependencies
# =================================================================
FROM ${BASE_IMAGE} AS base

USER root

# Install patched Nginx from the official nginx.org Alpine repository
# nginx.org no longer serves this key for download; it still signs the Alpine packages.
COPY docker/nginx/nginx_signing.rsa.pub /etc/apk/keys/nginx_signing.rsa.pub
ARG NGINX_VERSION
RUN set -eux; \
    apk add --no-cache ca-certificates curl; \
    NGINX_ALPINE_VERSION="$(egrep -o '^[0-9]+\.[0-9]+' /etc/alpine-release)"; \
    NGINX_REPOSITORY="https://nginx.org/packages/mainline/alpine/v${NGINX_ALPINE_VERSION}/main"; \
    sed -i 's|http://nginx.org/packages|https://nginx.org/packages|g' /etc/apk/repositories; \
    grep -qxF "@nginx ${NGINX_REPOSITORY}" /etc/apk/repositories || echo "@nginx ${NGINX_REPOSITORY}" >> /etc/apk/repositories; \
    apk add --no-cache --upgrade "nginx@nginx=${NGINX_VERSION}"; \
    rm -f /etc/nginx/nginx.conf /etc/nginx/conf.d/default.conf; \
    nginx -v

ARG USER_ID
ARG GROUP_ID

RUN docker-php-serversideup-set-id www-data $USER_ID:$GROUP_ID && \
    docker-php-serversideup-set-file-permissions --owner $USER_ID:$GROUP_ID --service nginx

WORKDIR /var/www/html
COPY --chown=www-data:www-data composer.json composer.lock ./
RUN --mount=type=cache,target=/tmp/cache \
    COMPOSER_CACHE_DIR=/tmp/cache composer install --no-dev --no-interaction --no-plugins --no-scripts --prefer-dist

USER www-data

# =================================================================
# Stage 2: Frontend assets compilation
# =================================================================
FROM ${AUBE_IMAGE} AS static-assets

WORKDIR /app
COPY package.json aube-lock.yaml aube-workspace.yaml ./
RUN --mount=type=cache,target=/root/.local/share/aube \
    aube install --dev --frozen-lockfile
COPY . .
RUN aube run --no-install build

# =================================================================
# Stage 3: Terminal dependencies (match the production Node.js ABI and libc)
# =================================================================
FROM ${AUBE_IMAGE} AS terminal-dependencies

RUN apk add --no-cache make g++ python3 && \
    strip /usr/local/bin/node
WORKDIR /terminal
COPY package.json aube-lock.yaml aube-workspace.yaml ./
RUN --mount=type=cache,target=/root/.local/share/aube \
    aube install --prod --frozen-lockfile && \
    rm -rf node_modules/.aube/node-addon-api@* \
        node_modules/.aube/node_modules/node-addon-api \
        node_modules/.aube/node-pty@*/node_modules/node-addon-api && \
    cd node_modules/node-pty && \
    rm -rf binding.gyp deps prebuilds scripts src third_party typings && \
    find build -type f ! -name pty.node -delete
COPY docker/coolify-terminal/terminal-server.js /terminal/terminal-server.js
COPY docker/coolify-terminal/terminal-utils.js /terminal/terminal-utils.js

# =================================================================
# Stage 4: cloudflared
# =================================================================
FROM ${FLUX_IMAGE} AS flux

FROM ${CLOUDFLARED_IMAGE} AS cloudflared

# =================================================================
# Production runtime
# =================================================================
FROM ${BASE_IMAGE} AS runtime

ARG USER_ID
ARG GROUP_ID
ARG POSTGRES_VERSION
ARG NGINX_VERSION
ARG PHP_UV_VERSION
ARG COOLIFY_VERSION
ARG CI=true

ENV COOLIFY_VERSION=${COOLIFY_VERSION}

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
RUN apk add --no-cache gnupg && \
    mkdir -p /usr/share/keyrings && \
    curl -fSsL https://www.postgresql.org/media/keys/ACCC4CF8.asc | gpg --dearmor > /usr/share/keyrings/postgresql.gpg

# Install system dependencies
RUN --mount=type=cache,target=/var/cache/apk \
    apk upgrade && \
    apk add --no-cache \
    postgresql${POSTGRES_VERSION}-client \
    libstdc++ \
    libatomic \
    openssh-client \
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
# gd: resizes profile pictures and icons that the browser did not compress
# uv: Reverb uses an ext-uv event loop instead of stream_select(), which fails at 1024 open files (FD_SETSIZE)
RUN install-php-extensions gd uv-${PHP_UV_VERSION}

# Configure shell aliases
RUN echo "alias ll='ls -al'" >> /etc/profile && \
    echo "alias a='php artisan'" >> /etc/profile && \
    echo "alias logs='tail -F storage/logs/laravel-\$(date -u +%F).log'" >> /etc/profile

# Install cloudflared, used by SSH connections through Cloudflare Tunnel
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared

# Configure PHP
COPY docker/production/etc/php/conf.d/zzz-custom-php.ini /usr/local/etc/php/conf.d/zzz-custom-php.ini
COPY docker/production/etc/php-fpm.d/zzzz-coolify-listen.conf /usr/local/etc/php-fpm.d/zzzz-coolify-listen.conf
ENV PHP_OPCACHE_ENABLE=1
# v5 defaults this to 0. Keep 1: app:init rebuilds the Laravel caches while php-fpm already runs.
ENV PHP_OPCACHE_VALIDATE_TIMESTAMPS=1
# v5 defaults to 256 MB with 32 MB interned strings. Every PHP CLI process has its own cache, so keep it small.
ENV PHP_OPCACHE_MEMORY_CONSUMPTION=128
ENV PHP_OPCACHE_INTERNED_STRINGS_BUFFER=16
RUN install -d -m 700 -o www-data -g www-data /var/www/opcache

# Configure entrypoint
COPY --chmod=755 docker/production/entrypoint.d/ /etc/entrypoint.d

# Copy application files from previous stages
COPY --from=base --chown=www-data:www-data /var/www/html/vendor ./vendor
COPY --from=static-assets --chown=www-data:www-data /app/public/build ./public/build

# Copy application source code
COPY --chown=www-data:www-data composer.json composer.lock ./
COPY --chown=www-data:www-data app ./app
COPY --chown=www-data:www-data bootstrap ./bootstrap
COPY --chown=www-data:www-data config ./config
COPY --chown=www-data:www-data database ./database
COPY --chown=www-data:www-data lang ./lang
COPY --chown=www-data:www-data public ./public
COPY --chown=www-data:www-data routes ./routes
COPY --chown=www-data:www-data storage ./storage
COPY --chown=www-data:www-data templates ./templates
COPY --chown=www-data:www-data resources/views ./resources/views
COPY --chown=www-data:www-data resources/image-scan ./resources/image-scan
COPY --chown=www-data:www-data artisan artisan
COPY --chown=www-data:www-data openapi.yaml ./openapi.yaml
COPY --chown=www-data:www-data changelogs/ ./changelogs/
COPY --chown=www-data:www-data release.json upstream.json ./

RUN composer dump-autoload

# Install terminal WebSocket server dependencies
COPY --from=terminal-dependencies /usr/local/bin/node /usr/local/bin/node
COPY --from=terminal-dependencies --chown=www-data:www-data /terminal /terminal

# Flux runs as www-data (s6 service flux) and reads its certificate from /data/coolify/flux/pki.
# Coolify writes the certificate from the database at each start of Flux, so the directory needs no volume.
COPY --from=flux /usr/local/bin/flux /usr/local/bin/flux
RUN install -d -o www-data -g www-data -m 0700 /data/coolify/flux
ENV FLUX_RUNTIME_UID=${USER_ID}

# Configure the Nginx site of the base image
ENV NGINX_CLIENT_MAX_BODY_SIZE=2048M
ENV NGINX_FASTCGI_BUFFERS="16 16k"
ENV NGINX_FASTCGI_BUFFER_SIZE=32k
ENV TRUSTED_PROXY=off

# Configure Nginx and S6 overlay
COPY docker/production/etc/nginx/conf.d/custom.conf /etc/nginx/conf.d/custom.conf
COPY docker/production/etc/nginx/server-opts.d/coolify.conf /etc/nginx/server-opts.d/coolify.conf
# Drop HSTS, which would force HTTPS on every subdomain of the dashboard domain, and the
# year-long caching of static files, which keeps files without a hash in their name stale after an upgrade
RUN sed -i '/Strict-Transport-Security/d' /etc/nginx/server-opts.d/security.conf && \
    rm /etc/nginx/server-opts.d/performance.conf
COPY --chmod=755 docker/production/etc/s6-overlay/ /etc/s6-overlay/

RUN mkdir -p /etc/nginx/conf.d && \
    chown -R www-data:www-data /etc/nginx && \
    chmod -R 755 /etc/nginx

ARG BASE_IMAGE
ARG DISTRO
ARG FLUX_IMAGE
ARG CREATED
ARG GIT_SHA

LABEL org.opencontainers.image.title="Coolify" \
    org.opencontainers.image.description="An open-source, self-hostable PaaS alternative to Vercel, Heroku & Netlify that lets you easily deploy static sites, databases, full-stack applications and 360+ one-click services on your own servers." \
    org.opencontainers.image.version="${COOLIFY_VERSION}" \
    org.opencontainers.image.revision="${GIT_SHA}" \
    org.opencontainers.image.created="${CREATED}" \
    org.opencontainers.image.licenses="Apache-2.0" \
    org.opencontainers.image.authors="coolLabs" \
    org.opencontainers.image.vendor="coolLabs" \
    org.opencontainers.image.url="https://coolify.io" \
    org.opencontainers.image.documentation="https://coolify.io/docs" \
    org.opencontainers.image.source="https://github.com/coollabsio/coolify" \
    org.opencontainers.image.base.name="${BASE_IMAGE%@*}" \
    org.opencontainers.image.base.digest="${BASE_IMAGE#*@}" \
    io.coolify.image.version="${COOLIFY_VERSION}" \
    io.coolify.image.distro="${DISTRO}" \
    io.coolify.image.variant="runtime" \
    io.coolify.image.flavor="" \
    io.coolify.image.shell="busybox" \
    io.coolify.image.package-manager="apk" \
    io.coolify.flux.image="${FLUX_IMAGE}"

# Switch to non-root user
USER www-data

# =================================================================
# Coolify without PHP, Composer packages and Node.js: docker build --target go
# =================================================================
# BuildKit skips these stages for the PHP image.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS go-programs
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" && \
    go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/coolify ./cmd/coolify

FROM ${ALPINE_IMAGE} AS go
ARG USER_ID
ARG GROUP_ID
ARG POSTGRES_VERSION
ARG COOLIFY_VERSION
ENV COOLIFY_VERSION=${COOLIFY_VERSION} COOLIFY_GO_ONLY=true

# ssh and scp for all remote work, git to read the repositories of cluster builds, ssh-keygen and openssl for keys,
# pg_dump for cleanup:database, ps (procps) for the cleanup of SSH connections, and curl for the health check and the
# public address.
# OpenSSH 10.6 for ML-DSA keys, until the base image uses Alpine 3.25
RUN echo "@v3.25 https://dl-cdn.alpinelinux.org/alpine/v3.25/main" >> /etc/apk/repositories && \
    apk add --no-cache --upgrade openssh-client-default@v3.25 openssh-keygen@v3.25

# Install PHP extensions
# gd: resizes profile pictures and icons that the browser did not compress
# uv: Reverb uses an ext-uv event loop instead of stream_select(), which fails at 1024 open files (FD_SETSIZE)
RUN install-php-extensions gd uv-${PHP_UV_VERSION}

# Configure shell aliases
RUN echo "alias ll='ls -al'" >> /etc/profile && \
    echo "alias a='php artisan'" >> /etc/profile && \
    echo "alias logs='tail -F storage/logs/laravel-\$(date -u +%F).log'" >> /etc/profile

# Install cloudflared, used by SSH connections through Cloudflare Tunnel
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared

# Configure PHP
COPY docker/production/etc/php/conf.d/zzz-custom-php.ini /usr/local/etc/php/conf.d/zzz-custom-php.ini
COPY docker/production/etc/php-fpm.d/zzzz-coolify-listen.conf /usr/local/etc/php-fpm.d/zzzz-coolify-listen.conf
ENV PHP_OPCACHE_ENABLE=1
# v5 defaults this to 0. Keep 1: app:init rebuilds the Laravel caches while php-fpm already runs.
ENV PHP_OPCACHE_VALIDATE_TIMESTAMPS=1
# v5 defaults to 256 MB with 32 MB interned strings. Every PHP CLI process has its own cache, so keep it small.
ENV PHP_OPCACHE_MEMORY_CONSUMPTION=128
ENV PHP_OPCACHE_INTERNED_STRINGS_BUFFER=16
RUN install -d -m 700 -o www-data -g www-data /var/www/opcache

# Configure entrypoint
COPY --chmod=755 docker/production/entrypoint.d/ /etc/entrypoint.d

# Copy application files from previous stages
COPY --from=base --chown=www-data:www-data /var/www/html/vendor ./vendor
COPY --from=static-assets --chown=www-data:www-data /app/public/build ./public/build

# Copy application source code
COPY --chown=www-data:www-data composer.json composer.lock ./
COPY --chown=www-data:www-data app ./app
COPY --chown=www-data:www-data bootstrap ./bootstrap
COPY --chown=www-data:www-data config ./config
COPY --chown=www-data:www-data database ./database
COPY --chown=www-data:www-data lang ./lang
COPY --chown=www-data:www-data public ./public
COPY --chown=www-data:www-data routes ./routes
COPY --chown=www-data:www-data storage ./storage
COPY --chown=www-data:www-data templates ./templates
COPY --chown=www-data:www-data resources/views ./resources/views
COPY --chown=www-data:www-data resources/image-scan ./resources/image-scan
COPY --chown=www-data:www-data artisan artisan
COPY --chown=www-data:www-data openapi.yaml ./openapi.yaml
COPY --chown=www-data:www-data changelogs/ ./changelogs/
COPY --chown=www-data:www-data release.json upstream.json ./

RUN composer dump-autoload

# Install terminal WebSocket server dependencies
COPY --from=terminal-dependencies /usr/local/bin/node /usr/local/bin/node
COPY --from=terminal-dependencies --chown=www-data:www-data /terminal /terminal

# Flux runs as www-data (s6 service flux) and reads its certificate from /data/coolify/flux/pki.
# Coolify writes the certificate from the database at each start of Flux, so the directory needs no volume.
COPY --from=flux /usr/local/bin/flux /usr/local/bin/flux
RUN install -d -o www-data -g www-data -m 0700 /data/coolify/flux
ENV FLUX_RUNTIME_UID=${USER_ID}

# Configure the Nginx site of the base image
ENV NGINX_CLIENT_MAX_BODY_SIZE=2048M
ENV NGINX_FASTCGI_BUFFERS="16 16k"
ENV NGINX_FASTCGI_BUFFER_SIZE=32k
ENV TRUSTED_PROXY=off

# Configure Nginx and S6 overlay
COPY docker/production/etc/nginx/conf.d/custom.conf /etc/nginx/conf.d/custom.conf
COPY docker/production/etc/nginx/server-opts.d/coolify.conf /etc/nginx/server-opts.d/coolify.conf
# Drop HSTS, which would force HTTPS on every subdomain of the dashboard domain, and the
# year-long caching of static files, which keeps files without a hash in their name stale after an upgrade
RUN sed -i '/Strict-Transport-Security/d' /etc/nginx/server-opts.d/security.conf && \
    rm /etc/nginx/server-opts.d/performance.conf
COPY --chmod=755 docker/production/etc/s6-overlay/ /etc/s6-overlay/

RUN mkdir -p /etc/nginx/conf.d && \
    chown -R www-data:www-data /etc/nginx && \
    chmod -R 755 /etc/nginx

ARG BASE_IMAGE
ARG DISTRO
ARG FLUX_IMAGE
ARG CREATED
ARG GIT_SHA

LABEL org.opencontainers.image.title="Coolify" \
    org.opencontainers.image.description="An open-source, self-hostable PaaS alternative to Vercel, Heroku & Netlify that lets you easily deploy static sites, databases, full-stack applications and 360+ one-click services on your own servers." \
    org.opencontainers.image.version="${COOLIFY_VERSION}" \
    org.opencontainers.image.revision="${GIT_SHA}" \
    org.opencontainers.image.created="${CREATED}" \
    org.opencontainers.image.licenses="Apache-2.0" \
    org.opencontainers.image.authors="coolLabs" \
    org.opencontainers.image.vendor="coolLabs" \
    org.opencontainers.image.url="https://coolify.io" \
    org.opencontainers.image.documentation="https://coolify.io/docs" \
    org.opencontainers.image.source="https://github.com/coollabsio/coolify" \
    org.opencontainers.image.base.name="${BASE_IMAGE%@*}" \
    org.opencontainers.image.base.digest="${BASE_IMAGE#*@}" \
    io.coolify.image.version="${COOLIFY_VERSION}" \
    io.coolify.image.distro="${DISTRO}" \
    io.coolify.image.variant="runtime" \
    io.coolify.image.flavor="" \
    io.coolify.image.shell="busybox" \
    io.coolify.image.package-manager="apk" \
    io.coolify.flux.image="${FLUX_IMAGE}"

# Switch to non-root user
USER www-data

# =================================================================
# Coolify without PHP, Composer packages and Node.js: docker build --target go
# =================================================================
# BuildKit skips these stages for the PHP image.
FROM --platform=$BUILDPLATFORM docker.io/library/golang:1.27.5-alpine@sha256:8a75a689dd0c842764e6df05ff6d8a06fd2c2824f3668352f747bef28e6b39fa AS go-programs
WORKDIR /src
COPY backend/go.mod backend/go.sum ./
RUN go mod download
COPY backend/ ./
ARG TARGETARCH
RUN --mount=type=cache,target=/root/.cache/go-build \
    export CGO_ENABLED=0 GOOS=linux GOARCH="$TARGETARCH" && \
    go build -mod=readonly -trimpath -ldflags="-s -w" -o /out/coolify ./cmd/coolify

FROM ${ALPINE_IMAGE} AS go
ARG USER_ID
ARG GROUP_ID
ARG POSTGRES_VERSION
ARG COOLIFY_VERSION
ENV COOLIFY_VERSION=${COOLIFY_VERSION} COOLIFY_GO_ONLY=true

# ssh and scp for all remote work, git to read the repositories of cluster builds, ssh-keygen and openssl for keys, pg_dump for cleanup:database, ps (procps) for the
# cleanup of SSH connections, and curl for the health check and the public address.
# OpenSSH 10.6 for ML-DSA keys, until this image uses Alpine 3.25.
RUN echo "@v3.25 https://dl-cdn.alpinelinux.org/alpine/v3.25/main" >> /etc/apk/repositories && \
    apk upgrade --no-cache && \
    apk add --no-cache ca-certificates curl git nginx openssl postgresql${POSTGRES_VERSION}-client procps-ng tini tzdata \
        openssh-client-default@v3.25 openssh-keygen@v3.25 && \
    { delgroup www-data 2>/dev/null || true; } && \
    addgroup -g $GROUP_ID www-data && \
    adduser -D -u $USER_ID -G www-data -h /home/www-data www-data && \
    chown -R www-data:www-data /var/lib/nginx /run/nginx && \
    install -d -o www-data -g www-data -m 700 /run/coolify && \
    printf "alias ll='ls -al'\nalias a=coolify\n" > /etc/profile.d/coolify.sh

WORKDIR /var/www/html
COPY --from=cloudflared /usr/local/bin/cloudflared /usr/local/bin/cloudflared
COPY public ./public
COPY --from=static-assets /app/public/build ./public/build
RUN rm -rf public/index.php public/vendor
COPY resources/image-scan ./resources/image-scan
COPY openapi.yaml release.json upstream.json ./
# Coolify writes the current service templates and changelogs here.
COPY --chown=www-data:www-data templates ./templates
COPY --chown=www-data:www-data changelogs ./changelogs
COPY --chown=www-data:www-data storage ./storage
COPY docker/production/go/nginx.conf /etc/nginx/nginx.conf
COPY --chmod=755 docker/production/php-shim /usr/local/bin/php
COPY --from=go-programs /out/ /usr/local/bin/

ARG ALPINE_IMAGE
ARG DISTRO
ARG CREATED
ARG GIT_SHA
LABEL org.opencontainers.image.title="Coolify" \
    org.opencontainers.image.description="An open-source, self-hostable PaaS alternative to Vercel, Heroku & Netlify that lets you easily deploy static sites, databases, full-stack applications and 360+ one-click services on your own servers." \
    org.opencontainers.image.version="${COOLIFY_VERSION}" \
    org.opencontainers.image.revision="${GIT_SHA}" \
    org.opencontainers.image.created="${CREATED}" \
    org.opencontainers.image.licenses="Apache-2.0" \
    org.opencontainers.image.authors="coolLabs" \
    org.opencontainers.image.vendor="coolLabs" \
    org.opencontainers.image.url="https://coolify.io" \
    org.opencontainers.image.documentation="https://coolify.io/docs" \
    org.opencontainers.image.source="https://github.com/coollabsio/coolify" \
    org.opencontainers.image.base.name="${ALPINE_IMAGE%@*}" \
    org.opencontainers.image.base.digest="${ALPINE_IMAGE#*@}" \
    io.coolify.image.version="${COOLIFY_VERSION}" \
    io.coolify.image.distro="${DISTRO}" \
    io.coolify.image.variant="go" \
    io.coolify.image.flavor="" \
    io.coolify.image.shell="busybox" \
    io.coolify.image.package-manager="apk"

USER www-data
EXPOSE 8080 6001 6002 7443
HEALTHCHECK --interval=10s --timeout=3s --start-period=1m CMD curl -fsS http://127.0.0.1:8080/api/health
# tini removes the ended SSH connections, which have no other parent.
ENTRYPOINT ["tini", "--"]
CMD ["coolify", "start"]

# Keep the default release image and its service graph PHP-only.
FROM runtime AS production
