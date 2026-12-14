<?php

namespace App\Support;

use Illuminate\Http\UploadedFile;
use ZipArchive;

class DatabaseBackupFileValidator
{
    private const BACKUP_SCAN_BYTES = 50 * 1024 * 1024;

    public const ALLOWED_EXTENSIONS = [
        'sql',
        'sql.gz',
        'gz',
        'zip',
        'tar',
        'tar.gz',
        'tgz',
        'dump',
        'bak',
        'bson',
        'bson.gz',
        'archive',
        'archive.gz',
        'bz2',
        'xz',
        'dmp',
        'db',
        'db.gz',
        'sqlite',
        'sqlite.gz',
        'sqlite3',
        'sqlite3.gz',
    ];

    private const DANGEROUS_EXTENSIONS = [
        'asp',
        'aspx',
        'bat',
        'bash',
        'cgi',
        'cmd',
        'com',
        'exe',
        'htm',
        'html',
        'jar',
        'js',
        'jsp',
        'php',
        'php3',
        'php4',
        'php5',
        'phtml',
        'pl',
        'ps1',
        'py',
        'rb',
        'sh',
    ];

    public static function hasAllowedExtension(string $name): bool
    {
        return self::extensionFor($name) !== null;
    }

    public static function isUploadAllowed(UploadedFile $file, int $maxBytes): bool
    {
        $originalName = $file->getClientOriginalName();
        $size = $file->getSize();

        if ($size === false || $size > $maxBytes) {
            return false;
        }

        $extension = self::extensionFor($originalName);
        if ($extension === null) {
            return false;
        }

        return self::contentMatchesExtension($file->getPathname(), $extension);
    }

    /**
     * Scan a stored backup file for PostgreSQL restore directives that lead to OS command
     * execution. The file is read as the restore reads it (see readBackupText()). A file that
     * cannot be read here returns false: the restore scan in the database container still
     * reads it after the decompression.
     */
    public static function fileContainsPostgresqlProgramExecution(string $path): bool
    {
        $contents = self::readBackupText($path);

        if ($contents === null) {
            return false;
        }

        return self::containsPostgresqlProgramExecution($contents);
    }

    public static function containsPostgresqlProgramExecution(string $sql): bool
    {
        if (str_starts_with($sql, 'PGDMP')) {
            return false;
        }

        $sql = self::withoutCopyData($sql);

        // psql meta-commands that can run a shell command, anywhere on a line. Same rules as
        // the restore scan in DatabaseImportCommandBuilder::buildPostgresRestoreScanScript().
        // The search for "program" after a \copy stops at the next \copy of the line, which is
        // tried itself, so that a line of them is not read again from each one.
        // A regex error (for example the backtrack limit) returns false and blocks.
        if (preg_match('~(?:^|[^\\\\])(?:\\\\\\\\)*\\\\(?:!|(?:o|out|gx?|w|write)[^\S\n][^\\\\\n]*\||copy[^\S\n](?:[^\\\\\np]++|p(?!rogram)|\\\\\\\\|\\\\(?!copy[^\S\n]))*+program|(?:setenv|e|edit|ef|ev|i|ir|include|include_relative)(?:\s|$)|(?:[^nbv\s\\\\]|[nbv][^\s\\\\])[^\s\\\\]*[^\S\n][^\\\\\n]*`)~mi', $sql) !== 0) {
            return true;
        }

        return self::containsPostgresqlProgramStatement($sql);
    }

    /**
     * Finds a TO/FROM PROGRAM token pair anywhere (dynamic SQL, DO blocks, function bodies),
     * a server-side large-object import or export, or ALTER SYSTEM:
     *
     *   (from|to) SEP+ program | lo_(import|export) SEP* "(" | alter SEP+ system SEP+ (set|reset)
     *
     * SEP is what PostgreSQL treats as whitespace between tokens: real whitespace, a block
     * comment (it may end at any later comment end, which covers nested comments), or a line
     * comment. Comments are not stripped first, because that cut inside string literals; a
     * commented-out PROGRAM statement is blocked too, which is the safer default. Comment forms
     * also match inside string literals, which can only block more input, never less.
     *
     * The input is read once, left to right, so the time is linear in its size. One regex with
     * these rules read the rest of the input again from every keyword that a comment followed,
     * which took quadratic time. All that the scan remembers is which tokens are still waited
     * for inside a line comment and inside a block comment.
     */
    private static function containsPostgresqlProgramStatement(string $sql): bool
    {
        // The token that each keyword waits for, by the first letter of the keyword. A keyword
        // only counts when whitespace and the token, or a comment, follow it.
        $waitsFor = ['f' => 'program', 't' => 'program', 'l' => '(', 'a' => 'system'];
        $keywords = '(?:from|to)(?=\s++program|\s*+(?:--|/\*))'
            .'|lo_(?:import|export)(?=\s*+(?:\(|--|/\*))'
            .'|alter(?=\s++system|\s*+(?:--|/\*))';
        // After a keyword, comment end or line end: whitespace, then a comment start or a token.
        $continuation = '(\s*+)(--|/\*|program|\(|system|set|reset)?';

        $inLineComment = [];  // waited-for token => true, until the line ends
        $inBlockComment = []; // waited-for token => first offset where a comment end closes the comment
        $patterns = [];
        $offset = 0;

        while (true) {
            // A comment end or a line end is only looked for while a token waits in such a comment.
            $ends = ($inBlockComment === [] ? '' : '|\*/').($inLineComment === [] ? '' : '|[\r\n]');
            $patterns[$ends] ??= '~(?:'.$keywords.$ends.')'.$continuation.'~i';
            $found = preg_match($patterns[$ends], $sql, $match, PREG_OFFSET_CAPTURE, $offset);
            if ($found !== 1) {
                return $found === false;
            }

            // The tokens that are waited for after this event (waited-for token => true), and
            // whether a separator came before.
            [$event, $at] = $match[0];
            $waiting = [];
            $separated = true;
            switch ($event[0]) {
                case '*':
                    foreach ($inBlockComment as $token => $from) {
                        if ($from <= $at) {
                            $waiting[$token] = true;
                        }
                    }
                    break;
                case "\r":
                case "\n":
                    $waiting = $inLineComment;
                    $inLineComment = [];
                    break;
                default:
                    $waiting[$waitsFor[strtolower($event[0])]] = true;
                    $separated = false;
            }

            while (true) {
                [$space, $offset] = $match[1];
                $offset += strlen($space);
                $next = strtolower($match[2][0] ?? '');

                if ($space !== '') {
                    $separated = true;

                    // The whitespace ran past the line end that ends a line comment.
                    if ($inLineComment !== [] && strpbrk($space, "\r\n") !== false) {
                        $waiting += $inLineComment;
                        $inLineComment = [];
                    }
                }

                if ($next === '--') {
                    $inLineComment += $waiting;
                    break;
                }
                if ($next === '/*') {
                    $inBlockComment += array_fill_keys(array_keys($waiting), $offset + 2);
                    break;
                }

                $token = $next === 'reset' ? 'set' : $next;
                if (! isset($waiting[$token]) || (! $separated && $token !== '(')) {
                    break;
                }
                if ($token !== 'system') {
                    return true;
                }

                // ALTER SYSTEM: SET or RESET has to follow.
                $waiting = ['set' => true];
                $separated = false;
                if (preg_match('~\G'.$continuation.'~i', $sql, $match, PREG_OFFSET_CAPTURE, $offset + strlen($token)) !== 1) {
                    return true;
                }
            }
        }
    }

    /**
     * Removes the table data of COPY ... FROM stdin blocks: rows are data, not SQL, and ordinary
     * text such as "how to program" matched the patterns. Same rules as the restore scan in
     * DatabaseImportCommandBuilder::POSTGRES_COPY_DATA_FILTER.
     *
     * A block starts at the line "COPY ... FROM stdin;" as pg_dump writes it, and ends at the line
     * "\." (psql also accepts "\.\r"). The SQL lines are read with the psql lexer rules (comments,
     * quoted strings and identifiers, dollar quotes, meta-commands), so that a COPY line inside a
     * comment or a string does not start a block. When a line can be read in more than one way,
     * or a COPY statement is not such a line, no later data is removed: the scan then reads more
     * input, never less.
     */
    private static function withoutCopyData(string $sql): string
    {
        $kept = '';
        $offset = 0;
        $length = strlen($sql);
        $lexer = ['state' => '', 'depth' => 0, 'tag' => ''];

        while ($offset < $length) {
            $lineEnd = strpos($sql, "\n", $offset);
            $lineEnd = $lineEnd === false ? $length : $lineEnd;
            $line = substr($sql, $offset, $lineEnd - $offset);
            $atTopLevel = $lexer['state'] === '';
            $read = self::readSqlLine($line, $lexer);
            if ($read === null) {
                return $kept.substr($sql, $offset);
            }

            $offset = min($lineEnd + 1, $length);
            $kept .= $line."\n";
            [$copies, $commented] = $read;
            if ($copies === 0) {
                continue;
            }
            if (! $atTopLevel || $copies !== 1 || $commented || $lexer['state'] !== '' || preg_match('/^COPY .* FROM stdin;$/', $line) !== 1) {
                return $kept.substr($sql, $offset);
            }

            $offset = preg_match('/^\\\\\\.\r?$/m', $sql, $terminator, PREG_OFFSET_CAPTURE, $offset) === 1
                ? $terminator[0][1] + strlen($terminator[0][0]) + 1
                : $length;
        }

        return $kept;
    }

    /**
     * Reads one SQL line as psql does and updates the lexer state that continues on the next
     * line: '' (top level), 'c' (block comment of $lexer['depth'] levels), 'q' (string), 'd'
     * (quoted identifier) or '$' (dollar quote that ends at $lexer['tag']).
     *
     * Returns the number of COPY keywords at the top level and whether a comment starts at the top
     * level, or null when psql can read the line in another way: a backslash before a closing quote
     * (standard_conforming_strings decides), a psql variable, a meta-command other than the ones
     * pg_dump writes, or a non-ASCII byte before a character that the lexer uses (a client-only
     * encoding such as SJIS reads the two bytes as one character).
     *
     * @param  array{state: string, depth: int, tag: string}  $lexer
     * @return array{0: int, 1: bool}|null
     */
    private static function readSqlLine(string $line, array &$lexer): ?array
    {
        if (preg_match('~[\x80-\xff][\\\\\'"$*/:-]~', $line) === 1) {
            return null;
        }

        $copies = 0;
        $commented = false;
        $at = 0;
        $length = strlen($line);

        while ($at < $length) {
            if ($lexer['state'] === 'c') {
                if (preg_match('~/\*|\*/~', $line, $match, PREG_OFFSET_CAPTURE, $at) !== 1) {
                    break;
                }
                $lexer['depth'] += $match[0][0] === '/*' ? 1 : -1;
                $lexer['state'] = $lexer['depth'] === 0 ? '' : 'c';
                $at = $match[0][1] + 2;
            } elseif ($lexer['state'] === 'q') {
                if (preg_match("~\\\\*'~", $line, $match, PREG_OFFSET_CAPTURE, $at) !== 1) {
                    break;
                }
                if (strlen($match[0][0]) % 2 === 0) {
                    return null;
                }
                $lexer['state'] = '';
                $at = $match[0][1] + strlen($match[0][0]);
            } elseif ($lexer['state'] === 'd' || $lexer['state'] === '$') {
                $end = $lexer['state'] === 'd' ? '"' : $lexer['tag'];
                $found = strpos($line, $end, $at);
                if ($found === false) {
                    break;
                }
                $lexer['state'] = '';
                $at = $found + strlen($end);
            } else {
                if (preg_match('~--|/\*|[\'"$:\\\\]|[A-Za-z_\x80-\xff][A-Za-z0-9_$\x80-\xff]*~', $line, $match, PREG_OFFSET_CAPTURE, $at) !== 1) {
                    break;
                }
                [$token, $start] = $match[0];
                $at = $start + strlen($token);

                if ($token === '--') {
                    return [$copies, true];
                }
                if ($token === '/*') {
                    $commented = true;
                    $lexer['state'] = 'c';
                    $lexer['depth'] = 1;
                } elseif ($token === "'") {
                    $lexer['state'] = 'q';
                } elseif ($token === '"') {
                    $lexer['state'] = 'd';
                } elseif ($token === '$') {
                    if (preg_match('~\G(?:[A-Za-z_\x80-\xff][A-Za-z0-9_\x80-\xff]*)?\$~', $line, $tag, 0, $at) === 1) {
                        $lexer['state'] = '$';
                        $lexer['tag'] = '$'.$tag[0];
                        $at += strlen($tag[0]);
                    }
                } elseif ($token === ':') {
                    if (($line[$at] ?? '') === ':') {
                        $at++;
                    } elseif (preg_match('~\G[A-Za-z0-9_\x80-\xff\'"]~', $line, $variable, 0, $at) === 1) {
                        return null;
                    }
                } elseif ($token === '\\') {
                    if (in_array($line[$at] ?? '', [';', ':'], true)) {
                        $at++;
                    } elseif (preg_match('~\G(?:connect|c|restrict|unrestrict)(?:[ \t]|$)~', $line, $command, 0, $at) === 1 && strpos($line, '\\', $at) === false) {
                        return [$copies, $commented];
                    } else {
                        return null;
                    }
                } elseif (strtolower($token) === 'copy') {
                    $copies++;
                }
            }
        }

        return [$copies, $commented];
    }

    private static function extensionFor(string $name): ?string
    {
        $lower = strtolower($name);
        $suffixes = array_map(fn (string $ext) => '.'.$ext, self::ALLOWED_EXTENSIONS);
        usort($suffixes, fn (string $a, string $b) => strlen($b) <=> strlen($a));

        foreach ($suffixes as $suffix) {
            if (! str_ends_with($lower, $suffix)) {
                continue;
            }

            $stem = substr($lower, 0, -strlen($suffix));
            if ($stem === '' || str_ends_with($stem, '.')) {
                return null;
            }

            $parts = array_filter(explode('.', $stem));
            if (array_intersect($parts, self::DANGEROUS_EXTENSIONS) !== []) {
                return null;
            }

            return ltrim($suffix, '.');
        }

        return null;
    }

    private static function contentMatchesExtension(string $path, string $extension): bool
    {
        $sample = (string) file_get_contents($path, false, null, 0, 4096);

        return match ($extension) {
            'sql' => self::looksLikeText($sample),
            'sql.gz', 'gz', 'tar.gz', 'tgz', 'bson.gz', 'archive.gz', 'db.gz', 'sqlite.gz', 'sqlite3.gz' => str_starts_with($sample, "\x1f\x8b"),
            'zip' => str_starts_with($sample, "PK\x03\x04") || str_starts_with($sample, "PK\x05\x06") || str_starts_with($sample, "PK\x07\x08"),
            'tar' => substr($sample, 257, 5) === 'ustar',
            'bz2' => str_starts_with($sample, 'BZh'),
            'xz' => str_starts_with($sample, "\xfd7zXZ\x00"),
            'dump', 'bak', 'archive', 'dmp' => str_starts_with($sample, 'PGDMP')
                || self::looksLikeText($sample),
            'bson' => self::looksLikeBson($path, $sample),
            'db', 'sqlite', 'sqlite3' => str_starts_with($sample, "SQLite format 3\0"),
            default => false,
        };
    }

    /**
     * Reads the first BACKUP_SCAN_BYTES of a backup as the restore reads it: bz2, xz and
     * single-file zip are decompressed first (DatabaseImportCommandBuilder::buildNormalizeScript()),
     * then one gzip layer (the "gunzip -cf" of the restore). Returns null when PHP cannot
     * decompress the file (xz, or bz2 without the bz2 extension) or the zip does not hold exactly
     * one file, which the restore rejects.
     */
    private static function readBackupText(string $path): ?string
    {
        $magic = (string) @file_get_contents($path, false, null, 0, 6);
        if (str_starts_with($magic, "\xfd7zXZ\x00") || (str_starts_with($magic, 'BZh') && ! function_exists('bzopen'))) {
            return null;
        }
        if (! str_starts_with($magic, 'BZh') && ! str_starts_with($magic, "PK\x03\x04")) {
            return self::readPossiblyGzippedText($path);
        }

        $source = str_starts_with($magic, 'BZh') ? @fopen('compress.bzip2://'.$path, 'rb') : self::openSingleZipEntry($path);
        if (! is_resource($source)) {
            return null;
        }
        $decompressed = @tempnam(sys_get_temp_dir(), 'coolify-backup-scan-');
        $target = $decompressed === false ? false : @fopen($decompressed, 'wb');
        try {
            if ($target === false) {
                return null;
            }
            $copied = stream_copy_to_stream($source, $target, self::BACKUP_SCAN_BYTES);
            fclose($target);

            return $copied === false ? null : self::readPossiblyGzippedText($decompressed);
        } finally {
            fclose($source);
            if ($decompressed !== false) {
                @unlink($decompressed);
            }
        }
    }

    /**
     * @return resource|null
     */
    private static function openSingleZipEntry(string $path): mixed
    {
        $zip = new ZipArchive;
        if ($zip->open($path, ZipArchive::RDONLY) !== true) {
            return null;
        }

        $files = [];
        for ($index = 0; $index < $zip->numFiles; $index++) {
            $name = (string) $zip->getNameIndex($index);
            if (! str_ends_with($name, '/')) {
                $files[] = $name;
            }
        }
        $stream = count($files) === 1 ? $zip->getStream($files[0]) : false;

        return $stream === false ? null : $stream;
    }

    private static function readPossiblyGzippedText(string $path): ?string
    {
        // Cap the scan so a huge legitimate dump cannot exhaust memory; the
        // remote pre-restore scanner inspects the full file as a second layer.
        $maxBytes = self::BACKUP_SCAN_BYTES;

        $handle = @fopen($path, 'rb');
        if ($handle === false) {
            return null;
        }
        $magic = (string) fread($handle, 2);
        fclose($handle);

        if ($magic === "\x1f\x8b") {
            $gz = @gzopen($path, 'rb');
            if ($gz === false) {
                return null;
            }

            $data = '';
            while (! gzeof($gz) && strlen($data) < $maxBytes) {
                $chunk = gzread($gz, 1024 * 1024);
                if ($chunk === false || $chunk === '') {
                    break;
                }
                $data .= $chunk;
            }
            gzclose($gz);

            return $data;
        }

        return (string) file_get_contents($path, false, null, 0, $maxBytes);
    }

    private static function looksLikeText(string $sample): bool
    {
        if ($sample === '' || str_contains($sample, "\0")) {
            return false;
        }

        return mb_check_encoding($sample, 'UTF-8') || mb_check_encoding($sample, 'ASCII');
    }

    private static function looksLikeBson(string $path, string $sample): bool
    {
        if (strlen($sample) < 5) {
            return false;
        }

        $documentLength = unpack('V', substr($sample, 0, 4))[1] ?? 0;
        $fileSize = filesize($path) ?: 0;

        return $documentLength >= 5 && $documentLength <= $fileSize;
    }
}
