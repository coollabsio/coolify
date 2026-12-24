<?php

use App\Models\StandalonePostgresql;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

foreach (['account', 'data-environment', 'serverops', 'resource-vulnerabilities'] as $page) {
    require_once __DIR__."/$page.php";
}

/** Updates the image of a standalone database and gives its image and the toast. */
function gapsUpdateDatabase(LaravelGoWebBrowser $browser, string $image, string $user, ?Closure $change, string $case = 'database'): array
{
    $path = vulnerabilities($case);
    dataKey();
    $change !== null && $change();
    accountLogin($browser, $user);
    $browser->random(['reservation']);
    $reply = serverOpsPost($browser, "$path/vulnerabilities/update-image", ['candidateRef' => $image]);
    $database = DB::table('standalone_postgresqls')->where('uuid', 'postgres-shop')->first();
    $browser->log[] = ['pins' => Cache::pull('image-scan:start-pin:'.StandalonePostgresql::class.":$database->id")];

    return [$reply->status, $database->image, json_decode(json_encode($reply->body), true)['toasts'][0][2] ?? null, DB::table('activity_log')->where('causer_type', 'App\Models\User')->count()];
}

describe('gaps of image updates', function () {
    it('restarts a database with the new image', function (string $image, string $saved, ?Closure $change = null, string $user = 'owner', string $case = 'database') {
        $seen = inBothRuntimes(fn (LaravelGoWebBrowser $browser): array => gapsUpdateDatabase($browser, $image, $user, $change, $case));
        expect($seen)->toBe([200, $saved, 'Update started.', 1]);
    })->with([
        'newer version' => ['postgres:16.9-alpine', 'postgres:16.9-alpine'],
        'newer build' => ['postgres:16', 'postgres:16', null, 'owner', 'newer build of a database'],
        'member with access' => ['postgres:16.9-alpine', 'postgres:16.9-alpine', null, 'granted'],
        'public port' => ['postgres:16.9-alpine', 'postgres:16.9-alpine', fn () => DB::table('standalone_postgresqls')->update(['is_public' => true, 'public_port' => 5432, 'restart_count' => 3])],
    ]);

    it('keeps the old image of a database that cannot restart', function (string $toast, Closure $change, string $image = 'postgres:16.9-alpine', string $kept = 'postgres:16.1-alpine', string $case = 'database') {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($image, $change, $case): array {
            $browser->onlyRefusals(false);

            return gapsUpdateDatabase($browser, $image, 'owner', $change, $case);
        });
        expect($seen)->toBe([200, $kept, $toast, 0]);
    })->with([
        'server off' => ['Server is not functional', fn () => DB::table('server_settings')->update(['is_reachable' => false])],
        'start in progress' => ['Another start, restart or import of this database is already in progress.', fn () => DB::table('activity_log')->insert(['log_name' => 'default', 'description' => '[]', 'properties' => json_encode(['type_uuid' => 'postgres-shop', 'operation' => 'database-start', 'status' => 'queued']), 'created_at' => now(), 'updated_at' => now()])],
        'start in progress, newer build' => ['Another start, restart or import of this database is already in progress.', fn () => DB::table('activity_log')->insert(['log_name' => 'default', 'description' => '[]', 'properties' => json_encode(['type_uuid' => 'postgres-shop', 'operation' => 'database-start', 'status' => 'queued']), 'created_at' => now(), 'updated_at' => now()]), 'postgres:16', 'postgres:16', 'newer build of a database'],
    ]);

    it('refuses an update of a database', function (string $user, int $status, string $image = 'postgres:16.9-alpine') {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($image, $user, $status): array {
            $browser->onlyRefusals($status !== 200);

            return gapsUpdateDatabase($browser, $image, $user, null);
        });
        expect($seen[0])->toBe($status)->and($seen[1])->toBe('postgres:16.1-alpine');
    })->with([['member', 403], ['root', 404], ['owner', 200, 'postgres:17']]);
});
