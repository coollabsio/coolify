<?php

use App\Models\Service;
use App\Models\ServiceDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Storage;
use Tests\Support\LaravelGoWrites\Support\Calls;

/*
 * POST /services/{uuid}/databases/{database_uuid}/imports/uploads. The case databases_uploads compares the upload itself in detail.
 */
return [
    'fixtures' => function (object $f): void {
        foreach (['stack', 'second'] as $name) {
            $service = Service::forceCreate($f->location + ['uuid' => "store-$name", 'name' => $name, 'server_id' => $f->server->id, 'docker_compose_raw' => "services:\n  db:\n    image: postgres:16\n"]);
            ServiceDatabase::forceCreate(['uuid' => "store-$name-db", 'name' => 'db', 'image' => 'postgres:16', 'service_id' => $service->id, 'status' => 'running:healthy']);
        }
    },
    'run' => function (object $f, Calls $call): void {
        $id = '5f0c1a52-3f0f-4d5e-8a0e-0123456789ab';
        $url = '/api/v1/services/store-stack/databases/store-stack-db/imports/uploads';
        $headers = ['Content-Type' => 'multipart/form-data; boundary=limit'];
        $reserved = 'database-import-uploads:reservations';
        $forget = fn () => array_map(Cache::forget(...), [$reserved, "$reserved:released:{$f->team->id}:api:$id"]);
        $form = function (array $fields, ?string $file, string $name): string {
            $body = '';
            foreach ($fields as $field => $value) {
                $body .= "--limit\r\nContent-Disposition: form-data; name=\"$field\"\r\n\r\n$value\r\n";
            }

            return $body.($file === null ? '' : "--limit\r\nContent-Disposition: form-data; name=\"file\"; filename=\"$name\"\r\nContent-Type: application/octet-stream\r\n\r\n$file\r\n").'--limit--';
        };
        $send = function (array $fields = [], ?string $file = 'SELECT 1;', string $name = 'dump.sql', int $status = 201, string $role = 'root', ?string $to = null) use ($call, $form, $url, $headers, $id): void {
            $call('POST', $to ?? $url, $form($fields + ['upload_id' => $id], $file, $name), $status, $role, $headers);
        };
        $forget();
        $call->files([]);
        if (disk_free_space(sys_get_temp_dir()) < max(0.1 * disk_total_space(sys_get_temp_dir()), 2 * 1024 ** 3) + 1024 ** 3) {
            throw new RuntimeException('PHP refuses uploads on this disk. Set TMPDIR to a folder on a disk with more free space.');
        }

        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $send(status: $status, role: $role);
        }
        foreach (['missing/databases/store-stack-db', 'store-stack/databases/missing', 'store-stack/databases/store-second-db', 'other-service/databases/store-stack-db'] as $path) {
            $send(status: 404, to: "/api/v1/services/$path/imports/uploads");
        }
        $send(file: null, status: 422);
        $send(['upload_id' => 'x'], status: 422);
        $send(name: 'dump.php', status: 422);
        $send(file: "a\0", status: 422);
        $forget();
        $send(role: 'write');
        $send(role: 'granted');
        $forget();
        $access = fn (string ...$levels) => $f->granted->teams()->updateExistingPivot($f->team, ['access' => json_encode([['scope' => 'project', 'uuid' => $f->project->uuid, 'levels' => $levels]])]);
        $access('read');
        $send(status: 403, role: 'granted');
        $part = ['dztotalchunkcount' => 2, 'dztotalfilesize' => 20];
        $send($part + ['dzchunkindex' => 0], "SELECT 1;\n", status: 200);
        $disk = Storage::disk('local');
        $call->files(collect([...$disk->allFiles('upload'), ...$disk->allFiles('chunks')])->mapWithKeys(fn (string $file): array => [$file => $disk->get($file)])->all());
        $send($part + ['dzchunkindex' => 1], "SELECT 2;\n");
        expect($disk->get("upload/imports/{$f->team->id}/store-stack-db/$id/restore"))->toBe("SELECT 1;\nSELECT 2;\n");
        $forget();
        $call->files([]);
    },
];
