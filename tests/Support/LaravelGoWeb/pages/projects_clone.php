<?php

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\LocalPersistentVolume;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use Illuminate\Support\Facades\DB;

/** Volumes, variables, tags and backups for the resources of the environment. */
function furnishShop(): void
{
    $place = stockShop();
    $id = fn (string $table, string $uuid): int => (int) DB::table($table)->where('uuid', $uuid)->value('id');
    foreach ([[Application::class, $id('applications', 'app-shop'), 'app-shop-data', false], [Application::class, $id('applications', 'app-shop'), 'shared', true],
        [StandalonePostgresql::class, $id('standalone_postgresqls', 'postgres-shop'), 'postgres-data-postgres-shop', false], [StandaloneRedis::class, $id('standalone_redis', 'more-redis'), 'other', false]] as [$class, $owner, $name, $external]) {
        LocalPersistentVolume::updateOrCreate(['name' => $name, 'resource_type' => $class, 'resource_id' => $owner], ['mount_path' => "/$name", 'is_external' => $external]);
    }
    EnvironmentVariable::create(['key' => 'TOKEN', 'value' => 'secret', 'is_preview' => false, 'resourceable_type' => StandalonePostgresql::class, 'resourceable_id' => $id('standalone_postgresqls', 'postgres-shop')]);
    DB::table('scheduled_database_backups')->insert(['uuid' => 'schedule-1', 'team_id' => 1, 'database_type' => StandalonePostgresql::class, 'database_id' => $id('standalone_postgresqls', 'postgres-shop'),
        'enabled' => true, 'save_s3' => false, 'frequency' => 'daily', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('standalone_redis')->where('uuid', 'more-redis')->update(['config_key' => 'cache']);
    DB::table('services')->whereIn('uuid', ['more-service-other', 'more-service-ghost', 'more-service-plausible'])->delete();
    DB::table('applications')->where('build_pack', 'dockercompose')->where('uuid', 'like', 'more-app-%')->delete();
}

describe('clone pages', function () {
    // PHP reads the resources without an order. Without the indexes, PostgreSQL gives the order of the table.
    beforeEach(fn () => DB::statement('ALTER ROLE CURRENT_USER SET enable_indexscan = off'));
    beforeEach(fn () => DB::statement('ALTER ROLE CURRENT_USER SET enable_bitmapscan = off'));
    afterEach(fn () => DB::statement('ALTER ROLE CURRENT_USER RESET ALL'));

    it('have the same props for each access', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            stockShop();
            $browser->random(['newName']);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            foreach (['project-shop/environment/env-staging', 'project-shop/environment/env-production', 'project-blog/environment/env-staging', 'project-cars/environment/env-none', 'project-none/environment/env-staging'] as $path) {
                $browser->visit("/project/$path/clone");
            }
        });
    })->with(LARAVEL_GO_WEB_ACCESS);

    it('copy the resources', function (string $user, array $form, array $grant = [], string $answer = '__COOLIFY_VOLUME_PRESENT__') {
        inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $form, $grant, $answer) {
            furnishShop();
            if ($grant !== []) {
                grantInBakery($lab, $grant);
            }
            $browser->random(['uuid', 'redirect', 'custom_labels', 'fqdn', 'fs_path', 'config_hash', 'container_name', 'manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea'], false);
            $browser->outside(ssh: [['match' => 'docker volume inspect', 'stdout' => $answer, 'optional' => true]]);
            accountLogin($browser, $user);
            $browser->visit('/projects');
            $destination = $form['selectedDestination'] ?? DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'node 2')->value('id'))->value('uuid');
            $browser->post('/project/project-shop/environment/'.($form['environment'] ?? 'env-staging').'/clone', [...$form, 'selectedDestination' => $destination], ['Accept' => 'application/json', 'Content-Type' => 'application/json']);
        });
    })->with([
        'environment' => ['owner', ['type' => 'environment', 'newName' => 'Copy/One']], 'project' => ['owner', ['type' => 'project', 'newName' => 'Copy One']], 'data' => ['owner', ['type' => 'environment', 'newName' => 'copy', 'cloneVolumeData' => true]],
        'missing volume' => ['owner', ['type' => 'environment', 'newName' => 'copy'], [], '__COOLIFY_VOLUME_ABSENT__'], 'taken environment' => ['owner', ['type' => 'environment', 'newName' => 'staging']], 'taken project' => ['owner', ['type' => 'project', 'newName' => 'Shop']],
        'taken in lower case' => ['owner', ['type' => 'environment', 'newName' => 'Staging']], 'no name' => ['owner', ['type' => 'environment']], 'bad name' => ['owner', ['type' => 'environment', 'newName' => '<b>']], 'long name' => ['owner', ['type' => 'environment', 'newName' => str_repeat('a', 256)]],
        'type' => ['owner', ['type' => 'x', 'newName' => 'copy']], 'empty destination' => ['owner', ['type' => 'environment', 'newName' => 'copy', 'selectedDestination' => '']], 'list' => ['owner', ['type' => 'environment', 'newName' => 'copy', 'selectedDestination' => ['a']]],
        'unknown destination' => ['owner', ['type' => 'environment', 'newName' => 'copy', 'selectedDestination' => 'none']], 'unknown environment' => ['owner', ['type' => 'environment', 'newName' => 'copy', 'environment' => 'none']],
        'member' => ['member', ['type' => 'environment', 'newName' => 'copy']], 'project grant' => ['granted', ['type' => 'environment', 'newName' => 'copy'], ['project', 'project-shop', 'write']], 'project grant to a project' => ['granted', ['type' => 'project', 'newName' => 'copy'], ['project', 'project-shop', 'write']],
        'environment grant' => ['granted', ['type' => 'environment', 'newName' => 'copy'], ['environment', 'env-staging', 'write']],
    ]);
});
