<?php

namespace Tests\Support\LaravelGoStubs;

/**
 * Makes the rclone configs in a transcript comparable: `rclone obscure` uses a random IV, so this shows the password.
 */
final class Rclone
{
    public static function reveal(array $transcript): array
    {
        array_walk_recursive($transcript, function (mixed &$value): void {
            if (is_string($value) && str_contains($value, '[storage]')) {
                $value = preg_replace_callback('/^pass = ([\w-]+)$/m', function (array $match): string {
                    $raw = base64_decode(strtr($match[1], '-_', '+/'));

                    return 'pass = '.openssl_decrypt(substr($raw, 16), 'aes-256-ctr', hex2bin('9c935b48730a554d6bfd7c63c886a92bd390198eb8128afbf4de162b8b95f638'), OPENSSL_RAW_DATA, substr($raw, 0, 16));
                }, $value);
            }
        });

        return $transcript;
    }
}
