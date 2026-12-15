<?php

namespace Tests\Golden\Support;

/**
 * Replaces the values that a fixture cannot fix. Everything else comes from the fixture and stays as is.
 *
 * Pure text functions without Laravel calls, so another stack can port them line by line.
 *
 * - ids that model hooks generated (passed in by the adapter): <cuid:N>, N by first appearance
 * - PEM blocks (generated certificates and keys): <pem:TYPE:N>, N by first appearance per type
 * - salted password hashes: <bcrypt>, <argon2>
 * - the build secrets hash (an HMAC with the key of the instance): COOLIFY_BUILD_SECRETS_HASH=<hash>
 * - random temporary names: /tmp/coolify-upload-<tmp>, /tmp/<checkout>
 */
final class GoldenNormalizer
{
    private const PEM = '/-----BEGIN ([A-Z0-9 ]+)-----\n.*?\n-----END \1-----/s';

    private const PATTERNS = [
        '/\$2[aby]\$\d\d\$[.\/A-Za-z0-9]{53}/' => '<bcrypt>',
        '/\$argon2(?:id|i|d)\$v=\d+\$m=\d+,t=\d+,p=\d+\$[A-Za-z0-9+\/]+\$[A-Za-z0-9+\/]+/' => '<argon2>',
        '/\/tmp\/coolify-upload-[A-Za-z0-9]+/' => '/tmp/coolify-upload-<tmp>',
        // The server checkout that reads the Compose file of the base branch (Application::loadComposeFile()), named with new_public_id().
        '/\/tmp\/(?!golden)[a-z0-9]{24}(?![A-Za-z0-9])/' => '/tmp/<checkout>',
        '/COOLIFY_BUILD_SECRETS_HASH=[0-9a-f]{64}/' => 'COOLIFY_BUILD_SECRETS_HASH=<hash>',
    ];

    /**
     * @param  array{calls: list<array<string, string>>, files: array<string, string>}  $transcript
     * @param  list<string>  $generatedIds
     * @return array{calls: list<array<string, string>>, files: array<string, string>}
     */
    public static function normalize(array $transcript, array $generatedIds): array
    {
        $state = ['ids' => array_fill_keys(array_filter($generatedIds, fn ($id) => $id !== ''), null), 'next' => 0, 'pems' => []];
        $text = function (string $value) use (&$state): string {
            return self::normalizeText($value, $state);
        };

        $calls = array_map(fn (array $call) => array_map($text, $call), $transcript['calls']);
        $files = [];
        foreach ($transcript['files'] as $path => $content) {
            $files[$text($path)] = $text($content);
        }
        ksort($files);

        return ['calls' => $calls, 'files' => $files];
    }

    /**
     * @param  array{ids: array<string, ?string>, next: int, pems: array<string, array<string, string>>}  $state
     */
    private static function normalizeText(string $value, array &$state): string
    {
        $value = preg_replace_callback(self::PEM, function (array $match) use (&$state) {
            $type = $match[1];
            $state['pems'][$type] ??= [];
            $state['pems'][$type][$match[0]] ??= '<pem:'.str_replace(' ', '_', $type).':'.(count($state['pems'][$type]) + 1).'>';

            return $state['pems'][$type][$match[0]];
        }, $value);

        $value = preg_replace(array_keys(self::PATTERNS), array_values(self::PATTERNS), $value);

        if ($state['ids'] === []) {
            return $value;
        }

        // Longest first, so an id that contains another id is replaced as a whole.
        $ids = array_keys($state['ids']);
        usort($ids, fn ($a, $b) => strlen($b) <=> strlen($a));
        $pattern = '/'.implode('|', array_map(fn ($id) => preg_quote($id, '/'), $ids)).'/';

        return preg_replace_callback($pattern, function (array $match) use (&$state) {
            $state['ids'][$match[0]] ??= '<cuid:'.(++$state['next']).'>';

            return $state['ids'][$match[0]];
        }, $value);
    }
}
