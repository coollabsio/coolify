<?php

namespace Tests\Golden\Support;

/**
 * Turns recorded processes into what a server receives: ordered calls and the files written.
 *
 * Pure text functions without Laravel calls, so another stack can port them line by line.
 *
 * A recorded process is ['command' => string, 'input' => ?string, 'uploads' => array<string, string>]
 * (uploads: local path => content, read while the process ran, for scp).
 *
 * Calls:
 *   via: batch   ssh runs a shell that reads the script on stdin (all command lists)
 *   via: stdin   ssh runs one command with data on stdin (for example `tee <path>`)
 *   via: scp     a file upload
 *   via: local   a process on the Coolify host
 *
 * File writes become `files['<host>:<path>']` (last content wins). In the script, the content is
 * replaced with `<file <path>>`, so the order of writes stays visible. A write through `docker exec`
 * (into the deployment helper container) becomes `files['helper:<path>']`.
 */
final class GoldenDecoder
{
    /** The remote command of a batch: a shell that reads the script from stdin. */
    private const BATCH_SHELL = 'sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"';

    /** `echo '<base64>' | [sudo] base64 -d | [sudo] tee [-a] <path>` */
    private const BASE64_WRITE = "/echo '([A-Za-z0-9+\\/=]*)' \\| ((?:sudo )?base64 -d \\| (?:sudo )?tee (?:-a )?)('(?:[^']|'\\\\'')*'|[^\\s;|&>]+)/";

    /** `echo '<text>' | [sudo] tee [-a] <path>` (multi-line text in single quotes) */
    private const TEXT_WRITE = "/echo '((?:[^']|'\\\\'')*)' \\| ((?:sudo )?tee (?:-a )?)('(?:[^']|'\\\\'')*'|[^\\s;|&>]+)/";

    /** One script line that runs a shell in a container: `[sudo] docker exec [-i] <container> bash -c '<script>'`. */
    private const CONTAINER_SHELL_LINE = "/^(?:sudo )?docker exec (?:-i )?\\S+ (?:bash|sh) -c '.*$/m";

    /** `echo '<base64>' | base64 -d | tee <path>` inside a single-quoted script, where each quote is `'\''`. */
    private const QUOTED_BASE64_WRITE = "/echo '\\\\''([A-Za-z0-9+\\/=]*)'\\\\'' \\| ((?:sudo )?base64 -d \\| (?:sudo )?tee (?:-a )?)([^\\s;|&>']+)/";

    /** A stdin command that writes its input to a file in a container: `[sudo] docker exec -i <container> tee <path>`. */
    private const CONTAINER_STDIN_WRITE = '/^(?:sudo )?docker exec -i \\S+ tee (\\S+)(?: > \\/dev\\/null)?$/';

    /** A whole stdin command that writes its input to a file: `[sudo] tee <path> > /dev/null`. */
    private const STDIN_WRITE = "/^(?:sudo )?tee ('(?:[^']|'\\\\'')*'|\\S+)(?: > \\/dev\\/null)?$/";

    /**
     * @param  list<array{command: string, input?: ?string, uploads?: array<string, string>}>  $processes
     * @param  array<string, string>  $hostNames  server address => name used in the output
     * @return array{calls: list<array<string, string>>, files: array<string, string>}
     */
    public static function decode(array $processes, array $hostNames): array
    {
        $calls = [];
        $files = [];
        foreach ($processes as $process) {
            $calls[] = self::decodeProcess($process, $hostNames, $files);
        }

        return ['calls' => $calls, 'files' => $files];
    }

    /**
     * @param  array{command: string, input?: ?string, uploads?: array<string, string>}  $process
     * @param  array<string, string>  $hostNames
     * @param  array<string, string>  $files
     * @return array<string, string>
     */
    private static function decodeProcess(array $process, array $hostNames, array &$files): array
    {
        $command = preg_replace('/^timeout \d+ /', '', trim($process['command']));
        $input = $process['input'] ?? null;
        $program = strtok($command, ' ');

        if ($program !== 'ssh' && $program !== 'scp' || ! str_contains($command, ' -- ')) {
            return array_filter(['via' => 'local', 'command' => $command, 'input' => $input], fn ($value) => $value !== null && $value !== '');
        }

        // The options before `--` (key path, mux socket, timeouts) are transport details, not behavior.
        $arguments = self::shellWords(substr($command, strpos($command, ' -- ') + 4));

        if ($program === 'scp') {
            [$source, $target] = $arguments;
            [$address, $path] = explode(':', $target, 2);
            $host = self::hostName($address, $hostNames);
            $files["{$host}:{$path}"] = $process['uploads'][$source] ?? '';

            return ['via' => 'scp', 'host' => $host, 'upload' => $path];
        }

        [$address, $remoteCommand] = $arguments + [1 => ''];
        $host = self::hostName($address, $hostNames);

        if ($remoteCommand === self::BATCH_SHELL) {
            return ['via' => 'batch', 'host' => $host, 'script' => self::decodeScript(rtrim((string) $input, "\n"), $host, $files)];
        }

        if ($input !== null && preg_match(self::CONTAINER_STDIN_WRITE, $remoteCommand, $match)) {
            $files["helper:{$match[1]}"] = $input;

            return ['via' => 'stdin', 'host' => $host, 'command' => $remoteCommand, 'input' => "<file {$match[1]}>"];
        }

        if ($input !== null && preg_match(self::STDIN_WRITE, $remoteCommand, $match)) {
            $path = self::unquote($match[1]);
            $files["{$host}:{$path}"] = $input;

            return ['via' => 'stdin', 'host' => $host, 'command' => $remoteCommand, 'input' => "<file {$path}>"];
        }

        return array_filter(['via' => 'stdin', 'host' => $host, 'command' => $remoteCommand, 'input' => $input], fn ($value) => $value !== null && $value !== '');
    }

    /**
     * Moves the content of `echo ... | tee <path>` writes into $files.
     *
     * @param  array<string, string>  $files
     */
    public static function decodeScript(string $script, string $host, array &$files): string
    {
        $script = preg_replace_callback(self::CONTAINER_SHELL_LINE, function (array $line) use (&$files) {
            return preg_replace_callback(self::QUOTED_BASE64_WRITE, function (array $match) use (&$files) {
                $files["helper:{$match[3]}"] = (string) base64_decode($match[1], true);

                return "echo '\\''<file {$match[3]}>'\\'' | {$match[2]}{$match[3]}";
            }, $line[0]);
        }, $script);

        $script = preg_replace_callback(self::BASE64_WRITE, function (array $match) use ($host, &$files) {
            $path = self::unquote($match[3]);
            $files["{$host}:{$path}"] = (string) base64_decode($match[1], true);

            return "echo '<file {$path}>' | {$match[2]}{$match[3]}";
        }, $script);

        return preg_replace_callback(self::TEXT_WRITE, function (array $match) use ($host, &$files) {
            $path = self::unquote($match[3]);
            $files["{$host}:{$path}"] = str_replace("'\\''", "'", $match[1])."\n";

            return "echo '<file {$path}>' | {$match[2]}{$match[3]}";
        }, $script);
    }

    /**
     * Splits a POSIX shell word list: single quotes, double quotes, backslash escapes.
     *
     * @return list<string>
     */
    public static function shellWords(string $line): array
    {
        $words = [];
        $word = null;
        $length = strlen($line);
        for ($i = 0; $i < $length; $i++) {
            $char = $line[$i];
            if ($char === "'") {
                $end = strpos($line, "'", $i + 1);
                $word = ($word ?? '').substr($line, $i + 1, $end - $i - 1);
                $i = $end;
            } elseif ($char === '"') {
                $word ??= '';
                for ($i++; $i < $length && $line[$i] !== '"'; $i++) {
                    if ($line[$i] === '\\' && in_array($line[$i + 1] ?? '', ['"', '\\', '$', '`'], true)) {
                        $i++;
                    }
                    $word .= $line[$i];
                }
            } elseif ($char === '\\') {
                $word = ($word ?? '').($line[++$i] ?? '');
            } elseif (ctype_space($char)) {
                if ($word !== null) {
                    $words[] = $word;
                    $word = null;
                }
            } else {
                $word = ($word ?? '').$char;
            }
        }
        if ($word !== null) {
            $words[] = $word;
        }

        return $words;
    }

    private static function unquote(string $path): string
    {
        return self::shellWords($path)[0] ?? $path;
    }

    /**
     * @param  array<string, string>  $hostNames
     */
    private static function hostName(string $address, array $hostNames): string
    {
        $ip = trim(str_contains($address, '@') ? substr($address, strrpos($address, '@') + 1) : $address, '[]');

        return $hostNames[$ip] ?? $ip;
    }
}
