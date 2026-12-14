<?php

/**
 * A minimal S3 endpoint for delete tests, run with `php -S`. A key named `status-<code>.dmp` is answered with that
 * status and a Location header, every other key with 204. Each request is appended to the file in REQUEST_LOG.
 */
$path = (string) parse_url($_SERVER['REQUEST_URI'], PHP_URL_PATH);
file_put_contents((string) getenv('REQUEST_LOG'), $_SERVER['REQUEST_METHOD'].' '.$path."\n", FILE_APPEND);

if (preg_match('#/status-(\d{3})\.dmp$#', $path, $matches) === 1) {
    http_response_code((int) $matches[1]);
    header('Location: http://127.0.0.1:1/redirected');

    return;
}

http_response_code(204);
