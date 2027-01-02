<?php

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use Tests\Support\LaravelGoWrites\Support\Calls;

$form = function (array $fields, ?string $file = null, string $name = 'dump.sql'): string {
    $body = '';
    foreach ($fields as $field => $value) {
        $body .= "--limit\r\nContent-Disposition: form-data; name=\"$field\"\r\n\r\n$value\r\n";
    }

    return $body.($file === null ? '' : "--limit\r\nContent-Disposition: form-data; name=\"file\"; filename=\"$name\"\r\nContent-Type: application/octet-stream\r\n\r\n$file\r\n").'--limit--';
};

// POST /databases/{uuid}/imports/uploads
return [
    'run' => function (object $f, Calls $call) use ($form): void {
        $id = '5f0c1a52-3f0f-4d5e-8a0e-0123456789ab';
        $url = "/api/v1/databases/{$f->database->uuid}/imports/uploads";
        $headers = ['Content-Type' => 'multipart/form-data; boundary=limit'];
        $reserved = 'database-import-uploads:reservations';
        $forget = fn () => array_map(Cache::forget(...), [$reserved, "$reserved:released:{$f->team->id}:api:$id"]);
        $send = function (array $fields, ?string $file = 'SELECT 1;', string $name = 'dump.sql', int $status = 201, string $role = 'root') use ($call, $form, $url, $headers): void {
            $call('POST', $url, $form($fields, $file, $name), $status, $role, $headers);
        };
        $forget();
        $call->files([]);
        $call->mayLog('PHP divides by the number of chunks');
        if (disk_free_space(sys_get_temp_dir()) < max(0.1 * disk_total_space(sys_get_temp_dir()), 2 * 1024 ** 3) + 1024 ** 3) {
            throw new RuntimeException('PHP refuses uploads on this disk. Set TMPDIR to a folder on a disk with more free space.');
        }

        // Access and validation
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404, 'scopedResource' => 404] as $role => $status) {
            $send(['upload_id' => $id], status: $status, role: $role);
        }
        $call('POST', '/api/v1/databases/missing/imports/uploads', $form(['upload_id' => $id], 'x'), 404, 'root', $headers);
        $call('POST', "/api/v1/databases/{$f->other->database->uuid}/imports/uploads", $form(['upload_id' => $id], 'x'), 404, 'root', $headers);
        $call('POST', $url, ['upload_id' => $id, 'file' => 'text'], 422);
        $call('POST', $url, null, 422);
        $send([], null, status: 422);
        $send(['upload_id' => 'x'], status: 422);
        $send(['upload_id' => $id, 'file' => 'text'], null, status: 422);
        foreach (['dump', 'dump.txt', '.sql', 'a..sql', 'a.php.sql', 'dump.sql.exe', 'dir/.sql'] as $name) {
            $send(['upload_id' => $id], name: $name, status: 422);
        }
        $send(['upload_id' => $id, 'dztotalfilesize' => 10 * 1024 ** 3 + 1], status: 422);
        $send(['upload_id' => $id, 'dztotalchunkcount' => 2, 'dzchunkindex' => 0], status: 422);
        $send(['upload_id' => $id, 'dztotalchunkcount' => 2, 'dzchunkindex' => 0, 'dztotalfilesize' => -1], status: 422);

        // Whole files
        $tar = str_pad(str_pad("a.sql\0", 100, "\0").sprintf("%07o\0%07o\0%07o\0%011o\0%011o\0", 0644, 0, 0, 0, 0).'        0', 257, "\0")."ustar\00000";
        $tar = str_pad($tar, 512, "\0");
        $tar = substr_replace($tar, sprintf("%06o\0 ", array_sum(unpack('C*', $tar))), 148, 8).str_repeat("\0", 1024);
        $sqlite = str_pad("SQLite format 3\0\x10\0\1\1\0\x40\x20\x20\0\0\0\1\0\0\0\2", 4096, "\0");
        // One stored file "a" with the text "x", and no date.
        $entry = "\x14\0\0\0\0\0\0\0\0\0".pack('VVVv', crc32('x'), 1, 1, 1);
        $zip = "PK\3\4$entry\0\0ax"."PK\1\2\x14\0$entry".str_repeat("\0", 16).'a'."PK\5\6\0\0\0\0\1\0\1\0".pack('VVv', 47, 32, 0);
        $files = [
            'a.sql' => "-- PostgreSQL database dump\nSELECT 'ä';", 'A.SQL.GZ' => gzencode('x'), 'a.tgz' => gzencode('x'), 'a.zip' => $zip, 'a.tar' => $tar, 'a.bz2' => 'BZh91AY&SY', 'a.xz' => "\xfd7zXZ\0\0\4",
            'a.dump' => "PGDMP\1\x0e\0", 'a.bak' => 'SELECT 1;', 'a.bson' => "\x05\0\0\0\0", 'a.sqlite3' => $sqlite, 'x\\y/a.sql' => 'SELECT 1;',
        ];
        foreach ($files as $name => $content) {
            $send(['upload_id' => $id], $content, $name);
            expect(Cache::has("$reserved:released:{$f->team->id}:api:$id"))->toBeTrue();
        }
        foreach (['a.sql' => "a\0", 'b.sql' => '', 'c.sql' => "\xff", 'a.gz' => 'x', 'a.zip' => 'PK', 'a.tar' => 'ustar', 'a.bz2' => 'BZ', 'a.xz' => 'xz', 'a.dmp' => "\1\0", 'a.bson' => "\x09\0\0\0\0", 'b.bson' => 'abc', 'a.db' => 'SQLite format 3'] as $name => $content) {
            $send(['upload_id' => $id], $content, $name, 422);
        }
        $send(['upload_id' => $id], role: 'write');
        $send(['upload_id' => $id], role: 'granted');
        $send(['upload_id' => $id, 'dztotalfilesize' => 4], status: 422);
        $forget();

        // Chunks. The files of a call are there before the next one.
        $keep = function () use ($call): void {
            $disk = Storage::disk('local');
            $call->files(collect([...$disk->allFiles('upload'), ...$disk->allFiles('chunks')])->mapWithKeys(fn (string $file): array => [$file => $disk->get($file)])->all());
        };
        $chunks = array_map(fn (int $i): string => "SELECT $i;\n", range(0, 11));
        $total = strlen(implode('', $chunks));
        foreach ([3, 11, 0, 10, 1, 2, 4, 4, 5, 6, 7, 8, 9] as $n => $index) {
            $send(['upload_id' => $id, 'dztotalchunkcount' => 12, 'dzchunkindex' => $index, 'dztotalfilesize' => $total], $chunks[$index], status: $n === 12 ? 201 : 200);
            $keep();
            expect(array_sum(Cache::get($reserved)["{$f->team->id}:api:$id"]['chunks']))->toBe(Cache::get($reserved)["{$f->team->id}:api:$id"]['received']);
        }
        expect(Storage::disk('local')->get("upload/imports/{$f->team->id}/{$f->database->uuid}/$id/restore"))->toBe(implode('', $chunks));
        $call->files([]);
        $forget();
        $part = ['upload_id' => $id, 'dztotalchunkcount' => 3, 'dztotalfilesize' => 20];
        $send($part + ['dzchunkindex' => 0], status: 200);
        $send($part + ['dzchunkindex' => 1], 'SELECT 12345;', status: 422);
        $send($part + ['dzchunkindex' => 0], status: 200);
        $send($part + ['dzchunkindex' => 1], status: 200);
        $send($part + ['dzchunkindex' => 2], status: 422);
        $forget();
        $send($part + ['dzchunkindex' => 0], str_repeat('a', 21), status: 422);
        $send(['dzchunkindex' => 0, 'dztotalchunkcount' => 1, 'upload_id' => $id]);
        $send(['dzchunkindex' => 0, 'dztotalchunkcount' => 1, 'upload_id' => $id], "\0", status: 422);
        $send(['dzchunkindex' => 'x', 'dztotalchunkcount' => 0, 'upload_id' => $id], status: 500);
        $send(['dztotalchunkcount' => 1, 'upload_id' => $id]);
        $forget();

        // Limits
        $reservation = fn (int $team, int $gib, int $expires = 7200): array => ['team' => $team, 'reserved' => $gib * 1024 ** 3, 'received' => $gib * 1024 ** 3, 'chunks' => [0 => $gib * 1024 ** 3], 'expires_at' => now()->getTimestamp() + $expires];
        foreach ([
            [507, ['a' => $reservation($f->team->id, 20)]],
            [201, ['a' => $reservation($f->team->id, 19)]],
            [201, ['a' => $reservation($f->team->id, 20, -1)]],
            [507, ['a' => $reservation($f->other->team->id, 100)]],
            [201, ['a' => $reservation($f->other->team->id, 99)]],
            [507, ['a' => ['received' => 0] + $reservation($f->other->team->id, 90)]],
        ] as [$status, $reservations]) {
            Cache::put($reserved, $reservations, 7200);
            $send(['upload_id' => $id], status: $status);
            $forget();
        }
        // A busy lock has no case: PHP waits for it with the time of the test, which stands still.

        // The newest three uploads stay
        $staged = "upload/imports/{$f->team->id}/{$f->database->uuid}";
        $call->files(["$staged/c/restore" => '1', "$staged/a/restore" => '2', "$staged/d/restore" => '3', "$staged/b/restore" => '4', "upload/imports/{$f->team->id}/another/x/restore" => '5']);
        $send(['upload_id' => $id]);
        $lock = Cache::lock("database-import:{$f->database->uuid}", 600);
        $lock->get();
        $send(['upload_id' => $id]);
        $lock->release();
        $forget();
    },
];
