<?php

namespace App\Support;

use InvalidArgumentException;

/**
 * Custom `docker build` options of an application.
 *
 * The text is split into shell words without a shell, so it cannot run commands. Only the options in
 * OPTIONS are accepted, because Coolify sets the others (tag, Dockerfile, network, output) itself.
 * Each option goes to the build command as escaped arguments, after the placeholders are replaced.
 */
final class DockerBuildOptions
{
    /**
     * The accepted options. True: the option takes a value. False: a switch (`--pull` or `--pull=false`).
     *
     * @var array<string, bool>
     */
    public const OPTIONS = [
        '--add-host' => true,
        '--build-arg' => true,
        '--cache-from' => true,
        '--cache-to' => true,
        '--label' => true,
        '--no-cache-filter' => true,
        '--platform' => true,
        '--pull' => false,
        '--shm-size' => true,
        '--ulimit' => true,
    ];

    /**
     * The placeholders, written as {{NAME}}. They have the values of the Coolify variables with the same name.
     */
    public const PLACEHOLDERS = ['COOLIFY_BRANCH', 'COOLIFY_RESOURCE_UUID', 'SOURCE_COMMIT'];

    public const MAX_LENGTH = 2000;

    /**
     * Split the options into arguments and check them.
     *
     * @return list<string>
     *
     * @throws InvalidArgumentException With a message for the user when the options are not valid.
     */
    public static function parse(?string $options): array
    {
        $options = trim((string) $options);
        if ($options === '') {
            return [];
        }
        if (strlen($options) > self::MAX_LENGTH) {
            throw new InvalidArgumentException('The custom Docker build options must not be longer than '.self::MAX_LENGTH.' characters.');
        }
        if (preg_match('/[\x00-\x1F\x7F]/', str_replace(["\t", "\n", "\r"], ' ', $options))) {
            throw new InvalidArgumentException('The custom Docker build options must not contain control characters.');
        }

        preg_match_all('/\{\{([^}]*)\}\}/', $options, $placeholders);
        foreach ($placeholders[1] as $placeholder) {
            if (! in_array($placeholder, self::PLACEHOLDERS, true)) {
                throw new InvalidArgumentException("Unknown placeholder {{{$placeholder}}}. Use one of: ".self::placeholderList().'.');
            }
        }

        $words = self::splitWords($options);
        $arguments = [];
        for ($index = 0; $index < count($words); $index++) {
            $word = $words[$index];
            [$option, $inlineValue] = str_contains($word, '=') ? explode('=', $word, 2) : [$word, null];

            if (! str_starts_with($option, '--')) {
                throw new InvalidArgumentException("Unexpected argument \"{$word}\". Each value must follow its option, for example --build-arg KEY=value.");
            }
            if (! array_key_exists($option, self::OPTIONS)) {
                throw new InvalidArgumentException("The option {$option} is not supported. Use one of: ".implode(', ', array_keys(self::OPTIONS)).'.');
            }

            if (self::OPTIONS[$option] === false) {
                if ($inlineValue !== null && ! in_array($inlineValue, ['true', 'false'], true)) {
                    throw new InvalidArgumentException("The option {$option} accepts only true or false.");
                }
                $arguments[] = $word;

                continue;
            }

            $value = $inlineValue;
            if ($value === null) {
                $value = $words[$index + 1] ?? null;
                if ($value === null || str_starts_with($value, '--')) {
                    throw new InvalidArgumentException("The option {$option} needs a value.");
                }
                $index++;
            }
            if ($value === '') {
                throw new InvalidArgumentException("The option {$option} needs a value.");
            }
            $arguments[] = "{$option}={$value}";
        }

        return $arguments;
    }

    /**
     * The options as escaped shell arguments with the placeholders replaced, with a leading space.
     * Empty when there are no options.
     *
     * @param  array<string, string|null>  $placeholderValues  The value of each placeholder, by name.
     */
    public static function toShellArguments(?string $options, array $placeholderValues): string
    {
        $replacements = [];
        foreach (self::PLACEHOLDERS as $placeholder) {
            $replacements[$placeholder] = (string) ($placeholderValues[$placeholder] ?? '');
        }

        $arguments = array_map(
            fn (string $argument) => escapeshellarg((string) preg_replace_callback(
                '/\{\{([^}]*)\}\}/',
                fn (array $match) => $replacements[$match[1]] ?? $match[0],
                $argument,
            )),
            self::parse($options),
        );

        return $arguments === [] ? '' : ' '.implode(' ', $arguments);
    }

    public static function placeholderList(): string
    {
        return implode(', ', array_map(fn (string $placeholder) => '{{'.$placeholder.'}}', self::PLACEHOLDERS));
    }

    /**
     * Split the text into words like a POSIX shell does: whitespace separates words, single quotes keep
     * the text as is, and in double quotes or unquoted text a backslash escapes the next character.
     * Nothing is expanded.
     *
     * @return list<string>
     */
    private static function splitWords(string $text): array
    {
        $words = [];
        $word = '';
        $inWord = false;
        $length = strlen($text);

        for ($position = 0; $position < $length; $position++) {
            $character = $text[$position];

            if (ctype_space($character)) {
                if ($inWord) {
                    $words[] = $word;
                    $word = '';
                    $inWord = false;
                }

                continue;
            }

            $inWord = true;
            if ($character === "'") {
                $end = strpos($text, "'", $position + 1);
                if ($end === false) {
                    throw new InvalidArgumentException('The custom Docker build options have a quote that is not closed.');
                }
                $word .= substr($text, $position + 1, $end - $position - 1);
                $position = $end;
            } elseif ($character === '"') {
                $position++;
                while ($position < $length && $text[$position] !== '"') {
                    if ($text[$position] === '\\' && $position + 1 < $length && in_array($text[$position + 1], ['"', '\\', '$', '`'], true)) {
                        $position++;
                    }
                    $word .= $text[$position];
                    $position++;
                }
                if ($position >= $length) {
                    throw new InvalidArgumentException('The custom Docker build options have a quote that is not closed.');
                }
            } elseif ($character === '\\' && $position + 1 < $length) {
                $position++;
                $word .= $text[$position];
            } else {
                $word .= $character;
            }
        }

        if ($inWord) {
            $words[] = $word;
        }

        return $words;
    }
}
