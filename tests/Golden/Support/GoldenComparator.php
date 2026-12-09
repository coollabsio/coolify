<?php

namespace Tests\Golden\Support;

use Symfony\Component\Yaml\Exception\ParseException;
use Symfony\Component\Yaml\Yaml;

/**
 * Semantic compare of two golden documents. Pure functions without Laravel calls.
 *
 * Files that end in .yml, .yaml or .json are parsed, so quoting, indentation and key order do not count.
 * Lists keep their order (command arguments and environment lists are ordered). All other values are
 * compared as text. The result is one line per difference, empty when the documents match.
 *
 * Exact mode needs no code here: it compares the dumped YAML text of the whole document.
 */
final class GoldenComparator
{
    /** Marks a key that one side does not have. */
    private const MISSING = "\0(missing)";

    /**
     * @param  array<string, mixed>  $expected
     * @param  array<string, mixed>  $actual
     * @return list<string>
     */
    public static function semanticDifferences(array $expected, array $actual): array
    {
        $differences = [];
        foreach (array_unique([...array_keys($expected), ...array_keys($actual)]) as $section) {
            if ($section === 'files') {
                $expectedFiles = $expected['files'] ?? [];
                $actualFiles = $actual['files'] ?? [];
                foreach (array_unique([...array_keys($expectedFiles), ...array_keys($actualFiles)]) as $path) {
                    $differences = [...$differences, ...self::compareValues(
                        "files[{$path}]",
                        self::parseFile($path, $expectedFiles[$path] ?? null),
                        self::parseFile($path, $actualFiles[$path] ?? null),
                    )];
                }

                continue;
            }
            $differences = [...$differences, ...self::compareValues($section, $expected[$section] ?? null, $actual[$section] ?? null)];
        }

        return $differences;
    }

    private static function parseFile(string $path, ?string $content): mixed
    {
        if ($content === null || ! preg_match('/\.(ya?ml|json)$/', $path)) {
            return $content;
        }
        try {
            return str_ends_with($path, '.json') ? json_decode($content, true, flags: JSON_THROW_ON_ERROR) : Yaml::parse($content);
        } catch (ParseException|\JsonException) {
            return $content;
        }
    }

    /**
     * @return list<string>
     */
    private static function compareValues(string $key, mixed $expected, mixed $actual): array
    {
        if (is_array($expected) && is_array($actual)) {
            $differences = [];
            foreach (array_unique([...array_keys($expected), ...array_keys($actual)]) as $child) {
                $differences = [...$differences, ...self::compareValues(
                    "{$key}.{$child}",
                    array_key_exists($child, $expected) ? $expected[$child] : self::MISSING,
                    array_key_exists($child, $actual) ? $actual[$child] : self::MISSING,
                )];
            }

            return $differences;
        }

        // Scalars compare by value as text: a new stack may write 5432 or '5432'.
        if (is_scalar($expected) && is_scalar($actual) && self::scalarText($expected) === self::scalarText($actual)) {
            return [];
        }
        if ($expected === $actual) {
            return [];
        }

        return ["{$key}: expected ".self::show($expected).', got '.self::show($actual)];
    }

    private static function scalarText(mixed $value): string
    {
        return is_bool($value) ? ($value ? 'true' : 'false') : (string) $value;
    }

    private static function show(mixed $value): string
    {
        if ($value === self::MISSING) {
            return '(missing)';
        }

        return json_encode($value, JSON_UNESCAPED_SLASHES | JSON_UNESCAPED_UNICODE);
    }
}
