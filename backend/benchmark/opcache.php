<?php

$cache = opcache_get_status(false);
if (PHP_SAPI !== 'fpm-fcgi' || ! ($cache['opcache_enabled'] ?? false) || ! opcache_is_script_cached('/var/www/html/public/index.php')) {
    http_response_code(503);
    exit;
}

echo PHP_VERSION;
