<?php

namespace App\Support;

/**
 * Builds the shell command of a Coolify health check. It runs inside the container,
 * as the `CMD-SHELL` form of a Docker health check or a Podman `--health-cmd`.
 */
class HealthCheckCommand
{
    /** The characters that a user command can use. Shell operators are blocked. */
    public const COMMAND_PATTERN = '/^[a-zA-Z0-9 \-_.\/:=@,+]+$/';

    public const MAX_COMMAND_LENGTH = 1000;

    /** The user command on one line, or null when it is not allowed. */
    public static function command(?string $command): ?string
    {
        $command = str_replace(["\r\n", "\r", "\n"], ' ', (string) $command);
        if ($command === '' || ! preg_match(self::COMMAND_PATTERN, $command) || strlen($command) > self::MAX_COMMAND_LENGTH) {
            return null;
        }

        return $command;
    }

    /**
     * A request with curl, or wget when the image has no curl. Invalid values fall back to safe defaults.
     * A 2xx or 3xx response passes. `$expectedErrorCode` (400-599) also passes, for example a 401 from
     * an endpoint behind authentication. `$expectedText` must be in the body; the caller checks that it
     * is safe (no control characters, at most 255 characters, not for HEAD).
     *
     * @return array{command: string, description: string}
     */
    public static function http(?string $method, ?string $scheme, ?string $host, int $port, ?string $path, ?int $expectedErrorCode = null, ?string $expectedText = null): array
    {
        $method = self::sanitize((string) $method, '/^[A-Z]+$/', 'GET');
        $scheme = self::sanitize((string) $scheme, '/^https?$/', 'http');
        $host = ValidationPatterns::isValidHealthCheckHost($host) ? formatHostForUrl($host) : 'localhost';
        $path = $path ? self::sanitize($path, '#^[a-zA-Z0-9/\-_.~%,;]+$#', '/') : '/';
        $url = escapeshellarg("{$scheme}://{$host}:{$port}{$path}");
        $description = "{$method}: {$scheme}://{$host}:{$port}{$path}";
        // curl -X HEAD waits for a response body that never comes, so HEAD needs -I.
        $curlOptions = $method === 'HEAD' ? ' -I' : ' -X '.escapeshellarg($method);
        // The wget fallback always sends GET. Existing apps whose endpoint rejects the configured
        // method pass only through this GET, and BusyBox wget cannot send most other methods.
        $wgetOptions = '';
        // The check runs inside the container, where apps often serve HTTPS with a self-signed certificate.
        if ($scheme === 'https') {
            $curlOptions .= ' -k';
            $wgetOptions .= ' --no-check-certificate';
        }
        $statusCheck = "curl -s{$curlOptions} -f {$url} > /dev/null || wget -q{$wgetOptions} -O- {$url} > /dev/null";
        if ($expectedErrorCode !== null && ($expectedErrorCode < 400 || $expectedErrorCode > 599)) {
            $expectedErrorCode = null;
        }
        if ($expectedErrorCode !== null) {
            $description .= " (or HTTP {$expectedErrorCode})";
            // curl does not follow redirects, so its code is the final one. wget follows redirects,
            // so the code must be in the last response: a 3xx response is never the last one.
            $statusCheck = "curl -s -o /dev/null -w '%{http_code}'{$curlOptions} {$url} | grep -qxE '[23][0-9][0-9]|{$expectedErrorCode}'"
                ." || wget -S{$wgetOptions} -O /dev/null {$url} 2>&1 | grep -qE 'HTTP/[0-9.]+ (2[0-9][0-9]|{$expectedErrorCode})'";
        }
        if ($expectedText === null || $expectedText === '') {
            return ['command' => "{$statusCheck} || exit 1", 'description' => $description];
        }

        // The text can contain credentials, so the description does not show it.
        $description .= ', and the response must contain the expected text';
        // Docker Compose interpolates $ in the healthcheck, so $$ keeps a literal $.
        $grepText = str_replace('$', '$$', escapeshellarg($expectedText));
        $textCheck = "curl -s{$curlOptions} {$url} | grep -qF -- {$grepText}"
            ." || wget -q{$wgetOptions} -O- {$url} 2>/dev/null | grep -qF -- {$grepText}";
        if ($expectedErrorCode !== null) {
            // wget writes the body of a 4xx or 5xx response only with --content-on-error. BusyBox wget
            // rejects that option, so it is a separate fallback after the plain wget.
            $textCheck .= " || wget -q{$wgetOptions} --content-on-error -O- {$url} 2>/dev/null | grep -qF -- {$grepText}";
        }

        return ['command' => "{ {$statusCheck}; } && { {$textCheck}; } || exit 1", 'description' => $description];
    }

    private static function sanitize(string $value, string $pattern, string $default): string
    {
        return preg_match($pattern, $value) ? $value : $default;
    }
}
