<?php

use App\Models\Application;
use App\Models\GithubApp;
use App\Models\InstanceSettings;
use App\Models\Server;
use App\Services\ServerTransfer\ServerTransferExporter;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Storage;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\ServerTransferFixture;

/** Import a server of another instance with a record of every transferred model. */
$resource = 'projects.0.environments.0';

/** Gives every record of a bundle another uuid, as if it came from another server. */
$other = function (array $bundle, string $ip, string $suffix) use (&$other): array {
    $rename = function (mixed $value) use (&$rename, $suffix): mixed {
        if (! is_array($value)) {
            return $value;
        }
        $out = [];
        foreach ($value as $key => $item) {
            $id = $key === 'uuid' || str_ends_with((string) $key, '_uuid');
            $out[$key] = match (true) {
                $id && is_string($item) && $item !== '' => substr($item, 0, 20).$suffix,
                str_ends_with((string) $key, '_uuids') && is_array($item) => array_map(fn (string $uuid): string => substr($uuid, 0, 20).$suffix, $item),
                default => $rename($item),
            };
        }

        return $out;
    };
    $bundle = $rename($bundle);
    data_set($bundle, 'server.ip', $ip);

    return $bundle;
};

return [
    'fixtures' => function (object $f): void {
        InstanceSettings::query()->update(['fqdn' => 'https://coolify-b.test']);
        config(['filesystems.disks.images.root' => storage_path('app/images')]);
        Storage::forgetDisk('images');
        DB::beginTransaction();
        $server = ServerTransferFixture::seed();
        ServerTransferFixture::fuzz();
        $f->bundle = json_decode(json_encode(app(ServerTransferExporter::class)->export($server->fresh()), JSON_THROW_ON_ERROR), true);
        DB::rollBack();
        Server::flushIdentityMap();
        Storage::disk('images')->deleteDirectory('project-icons');
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 1024, 'private_key_type' => OPENSSL_KEYTYPE_RSA]), $f->weakKey);

        GithubApp::forceCreate(['uuid' => 'system-github', 'name' => 'System', 'team_id' => 0, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_system_wide' => true]);
        $f->tokens['importer'] = $f->user->createToken('importer', ['write', 'deploy'], teamId: $f->team->id)->plainTextToken;
        $token = $f->user->createToken('server', ['read', 'write', 'deploy'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
    },
    'run' => function (object $f, Calls $call) use ($resource, $other): void {
        config()->set('constants.coolify.self_hosted', true);
        $call->random(['claim_id', 'sentinel_token']);
        $send = fn (mixed $body, int $status = 422, string $role = 'importer') => $call('POST', '/api/v1/servers/import', $body, $status, $role);
        $with = function (array $changes, ?array $bundle = null) use ($f): array {
            $bundle ??= $f->bundle;
            foreach ($changes as $path => $value) {
                $value === '<unset>' ? data_forget($bundle, $path) : data_set($bundle, $path, $value);
            }

            return $bundle;
        };
        $refuse = fn (array $changes) => $send(['bundle' => $with($changes)]);

        // Access
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'write' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedElsewhere' => 403, 'server' => 403, 'importer' => 200, 'foreign' => 200, 'root' => 200] as $role => $status) {
            $send(['bundle' => $f->bundle, 'dry_run' => true], $status, $role);
        }

        // Fields of the request
        foreach (['' => 400, '[]' => 400, '{"bundle":' => 400] as $body => $status) {
            $send($body, $status);
        }
        foreach ([
            ['x' => 1], ['bundle' => 'x'], ['bundle' => []], ['bundle' => null], ['bundle' => [1]], ['bundle' => $f->bundle, 'dry_run' => 'x'], ['bundle' => $f->bundle, 'preserve_uuids' => 'x', 'adopt_mode' => [1]],
            ['bundle' => $f->bundle, 'server_uuid' => 'x', 'team_id' => 0], ['bundle' => $f->bundle, 'preserve_uuids' => false],
        ] as $body) {
            $send($body);
        }

        // Every rule of the bundle
        foreach ([
            ['schema_version' => '<unset>'], ['schema_version' => 2], ['coolify_version' => ''], ['coolify_version' => '99.0.0'], ['export_id' => 5],
            ['server' => 'x'], ['server' => '<unset>', 'private_key' => '<unset>', 'destinations' => '<unset>', 'projects' => '<unset>'], ['server.user' => '<unset>', 'server.ip' => '<unset>'], ['private_key.private_key' => ''],
            ['server.uuid' => '../x'], ['server.uuid' => ['a']], ["$resource.applications.0.uuid" => str_repeat('a', 65)], ["$resource.databases.0.scheduled_backups.0.s3_storage_uuids" => ['a b', 5]],
            ["$resource.databases.0.scheduled_backups.0.s3_storage_uuids" => 'a b'], ['warnings' => array_fill(0, 1001, 'x')], ['destinations' => array_fill(0, 1001, ['name' => 'x'])],
            ['server.ip' => 'a b'], ['server.port' => 70000, 'server.user' => 'ro ot'], ['server.name' => str_repeat('a', 256)], ['server.ip' => ''], ['server.port' => 'x'],
            ['server.proxy.last_saved_settings' => 'x; id'], ['server.proxy.redirect_url' => "https://a\nb"], ['destinations.0.network' => 'a b'], ['destinations.0.network' => ['a']],
            ['github_apps.0.html_url' => 'ftp://github.example.com', 'github_apps.0.api_url' => ['x']], ['gitlab_apps.0.html_url' => 'x', 'gitea_apps.0.api_url' => 'javascript:x'],
            ['s3_storages.0.endpoint' => 'https://10.0.0.1'], ['s3_storages.0.endpoint' => null], ['s3_storages.0.endpoint' => ['x']], ['s3_storages.0.bucket' => 'a..b'], ['s3_storages.0.bucket' => null], ['s3_storages.0.type' => 'sftp'],
            ['ssl_certificates.0.ssl_certificate' => '/etc/passwd', 'ssl_certificates.0.ssl_private_key' => 'file:///etc/passwd'], ['ssl_certificates.0.configuration_dir' => '/a;id', 'ssl_certificates.0.mount_path' => ['a']],
            ['ssl_certificates.0.common_name' => 'a b', 'ssl_certificates.0.is_ca_certificate' => false], ['ssl_certificates.0.common_name' => "a\nb"], ['ssl_certificates.0.common_name' => 'a_b/c'], ['ssl_certificates.0.subject_alternative_names' => 'x'], ['ssl_certificates.0.subject_alternative_names' => ['x' => 'DNS:a']], ['ssl_certificates.0.subject_alternative_names' => ['DNS:a b', 'IP:x', 5]],
            ['volume_backups.0.frequency' => 'x', 'server.settings.docker_cleanup_frequency' => 'x', 'server.settings.patch_check_frequency' => ['x'], 'server.settings.server_disk_usage_check_frequency' => ''],
            ["$resource.applications.0.attributes.fqdn" => 'not a domain'], ["$resource.applications.0.attributes.fqdn" => ['x']], ["$resource.applications.0.attributes.fqdn" => 'https://a.test/$(id),https://b.test'], ["$resource.applications.0.attributes.docker_compose_domains" => '{"web":{"domain":"`x`"}}'],
            ["$resource.applications.0.attributes.http_basic_auth_bcrypt_cost" => 15, "$resource.applications.0.attributes.http_basic_auth_argon2id_memory_cost" => 1, "$resource.applications.0.attributes.http_basic_auth_argon2id_time_cost" => 'x'],
            ["$resource.applications.0.previews.0.fqdn" => 'x y', "$resource.applications.0.previews.0.docker_compose_domains" => ['web' => ['domain' => 5]]],
            ["$resource.applications.0.persistent_storages.0.mount_path" => '/a$(id)', "$resource.applications.0.persistent_storages.0.host_path" => ['x']], ["$resource.applications.0.file_storages.0.fs_path" => '/a;b', "$resource.applications.0.file_storages.0.mount_path" => '`x`'],
            ["$resource.applications.0.scheduled_tasks.0" => []], ["$resource.applications.0.scheduled_tasks.0.container" => 'a;b', "$resource.applications.0.scheduled_tasks.0.frequency" => 'x', "$resource.applications.0.scheduled_tasks.0.disabled_reason" => str_repeat('a', 1001)],
            ["$resource.databases.0.attributes.public_port" => 70000, "$resource.databases.1.attributes.ports_mappings" => '80;id', "$resource.databases.2.attributes.ports_mappings" => ['x']], ["$resource.databases.0.scheduled_backups.0.frequency" => 'x', "$resource.databases.0.scheduled_backups.0.databases_to_backup" => 'a;b'],
            ["$resource.services.0.applications.0.attributes.name" => 'a;b', "$resource.services.0.databases.0.attributes.name" => '$(id)'], ["$resource.services.0.applications.0.attributes.fqdn" => 'x y'],
            ["$resource.applications.0.attributes.docker_compose" => ['x'], "$resource.services.0.attributes.docker_compose_raw" => 5, "$resource.services.0.attributes.docker_compose" => ['x']],
        ] as $changes) {
            $refuse($changes);
        }

        // An import that fails in the middle keeps nothing
        $refuse(["$resource.services.0.applications.0.file_storages" => [['fs_path' => '/data/a', 'mount_path' => '/a', 'chown' => 'a b']]]);
        $refuse(["$resource.services.0.applications.0.file_storages" => [['fs_path' => '/data/a', 'mount_path' => '/a', 'chmod' => '999']]]);
        $refuse(["$resource.services.0.applications.0.file_storages" => [['mount_path' => '/a']]]);
        $refuse(["$resource.services.0.applications.0.file_storages" => [['fs_path' => '../a', 'mount_path' => '/a', 'is_host_file' => true]]]);
        $refuse(["$resource.databases.0.type" => 'StandaloneOracle']);
        $refuse(['s3_storages.0.private_key_uuid' => 'missing']);
        $refuse(['private_keys.1.private_key' => 'not a key', 'private_keys.1.fingerprint' => null]);
        $refuse(['private_keys.1.private_key' => '']);

        // An environment has each resource of a coolify.json once
        $unlinked = [];
        foreach (['applications', 'databases', 'services'] as $kind) {
            foreach (array_keys(data_get($f->bundle, "$resource.$kind")) as $key) {
                $unlinked["$resource.$kind.$key.attributes.config_key"] = null;
            }
        }

        // Import, and the same bundle again
        $call->mayLog('dns');
        $send(['bundle' => $f->bundle], 201);
        $send(['bundle' => $f->bundle, 'dry_run' => true], 200);
        $send(['bundle' => $f->bundle]);
        $send(['bundle' => $f->bundle], 422, 'foreign');
        $send(['bundle' => $with(['server.uuid' => 'second-server'])]);
        // Adopt mode needs the uuid of each resource, and the other mode gives the resources new ones.
        $second = $with(['server.uuid' => 'second-server', 'server.ip' => '10.88.0.11'] + $unlinked);
        $send(['bundle' => $second]);
        $send(['bundle' => $second, 'adopt_mode' => false], 201);
        // Another team cannot take a preview of the first team, or its domain.
        $third = $with(['server.ip' => '10.88.0.12']);
        $send(['bundle' => $third, 'adopt_mode' => false], 422, 'foreign');
        $send(['bundle' => $third, 'adopt_mode' => false, 'preserve_uuids' => false], 422, 'foreign');
        $send(['bundle' => $with(["$resource.applications.0.previews" => [], "$resource.applications.1.previews" => [], "$resource.applications.2.previews" => []], $third), 'adopt_mode' => false, 'preserve_uuids' => false], 201, 'foreign');

        // Everything that the target does not have gives a warning
        $lost = $other($f->bundle, '10.88.0.13', 'lost');
        $lost = $with(['github_apps' => [], 'gitlab_apps' => [], 'gitea_apps' => [], 's3_storages' => [], 'integration_tokens' => [], 'dns_zones' => [], 'cloud_provider_tokens' => [], 'private_keys' => [],
            'warnings' => ['From the source', 'From the source'], 'destinations' => [], "$resource.canvas_positions" => ['nothing' => ['x' => 1]], "$resource.applications.0.previews" => [],
            "$resource.resource_links.0.target.uuid" => 'nothing', 'image_scan_policies.1.scope_uuid' => 'nothing', 'image_scan_policies.0.gate_mode' => 'x', 'image_scan_ignores.0.resource_uuid' => 'nothing',
            'projects.0.icon' => ['content_base64' => '!'], 'post_transfer_checklist' => ['Open {target_url}/x', 'Open {target_url}/x', 5]], $lost);
        $send(['bundle' => $lost], 201);
        // A bundle of an older version: no flags, one secret source, the parts of a service without attributes.
        $old = $other($f->bundle, '10.88.0.14', 'old');
        $old = $with([
            'server.user' => 'deploy', 'server.proxy.unknown_host_status' => '<unset>', 'server.server_role' => '<unset>', 'server.is_build_server' => true, 's3_storages.0.type' => '<unset>', 's3_storages.0.name' => '',
            'server.settings.is_logdrain_axiom_enabled' => true, 'server.settings.logdrain_axiom_dataset_name' => 'logs', 'server.settings.logdrain_axiom_api_key' => 'secret', 'server.settings.ssh_host_key' => 'nonsense',
            'private_keys.0.private_key' => $f->weakKey, 'private_key.private_key' => $f->weakKey, 'private_keys.0.fingerprint' => null, 'github_runner_config.max_runners' => 99,
            'image_scan_policies.0.gate_mode' => '<unset>', 'image_scan_policies.0.gate_enabled' => true, 'image_scan_ignores.0.reason' => '', 'image_scan_ignores.0.vulnerability_id' => '', 'image_scan_ignores.0.expires_at' => 'x',
            "$resource.applications.0.checks_health_check_response_text" => '<unset>', "$resource.applications.0.secret_manager_link" => data_get($old, "$resource.applications.0.secret_manager_links.0"), "$resource.applications.0.secret_manager_links" => '<unset>',
            "$resource.applications.0.previews" => [], "$resource.applications.0.source" => ['type' => 'github_app', 'uuid' => 'system-github', 'system_wide' => true], "$resource.applications.0.environment_variables" => [['key' => 'my-var', 'value' => '1'], ['key' => 'OTHER', 'value' => null], ['key' => 'my-var', 'value' => '2']],
            // Older applications have a directory without the leading slash.
            "$resource.applications.1.attributes.base_directory" => 'app', "$resource.applications.1.attributes.publish_directory" => 'dist',
            "$resource.applications.1.source" => null, "$resource.applications.1.settings.is_static" => true, "$resource.applications.1.attributes.ports_exposes" => '3000', "$resource.applications.1.persistent_storages" => [['name' => 'old', 'mount_path' => '/data', 'standalone_sqlite_uuid' => 'nothing']],
            "$resource.services.0.applications.0" => ['name' => 'thin', 'image' => 'nginx', 'unknown' => 1], "$resource.services.0.databases.0" => ['image' => 'postgres:16', 'status' => 'running'],
            "$resource.databases.0.scheduled_backups.0.s3_storage_uuids" => '<unset>', 'projects.0.icon.content_base64' => base64_encode('GIF89a'), "$resource.name" => 'production', 'projects.0.name' => '<b>Old</b>',
        ], $old);
        $send(['bundle' => $old], 201);
        $send(['bundle' => $with(['github_runner_config.github_app_uuid' => 'nothing', 'server.uuid' => 'store-server', 'server.ip' => '10.0.0.1'], $old), 'dry_run' => true], 200);

        // DNS records: the provider still has the comment of the source, or the user changed the record.
        // The fuzzed bundle has no owned record and an unknown provider, so an import would not ask the provider.
        $comment = data_get($f->bundle, 'managed_dns_records.0.ownership_comment');
        $record = ['type' => 'A', 'name' => 'shop.example.com', 'content' => '192.0.2.10', 'owned' => true] + data_get($f->bundle, 'managed_dns_records.0');
        $token = array_search($record['integration_token_uuid'], array_column($f->bundle['integration_tokens'], 'uuid'), true);
        $owned = $with(['managed_dns_records.0' => $record, "integration_tokens.$token.provider" => 'cloudflare', "integration_tokens.$token.capabilities" => ['dns']]);
        // Each import has another record, because a zone manages a record once.
        foreach (['match' => $record['content'], 'changed' => '192.0.2.99'] as $name => $content) {
            $call->outside(http: [
                ['match' => 'GET https://api.cloudflare.com', 'body' => ['success' => true, 'result' => ['id' => "record-$name", 'type' => $record['type'], 'name' => $record['name'], 'content' => $content, 'comment' => $comment]]],
                ['match' => 'PATCH https://api.cloudflare.com', 'body' => ['success' => true, 'result' => []]],
            ]);
            $send(['bundle' => $with(["$resource.applications.0.previews" => [], 'managed_dns_records.0.provider_record_id' => "record-$name"], $other($owned, $name === 'match' ? '10.88.0.15' : '10.88.0.16', $name))], 201);
        }

        // The claim fails: the import stays
        foreach (['10.88.0.17' => ['mkdir -p', 'Permission denied'], '10.88.0.19' => ['owner.json', 'No space left on device']] as $ip => [$match, $error]) {
            $call->outside(ssh: [['match' => $match, 'exit_code' => 1, 'stderr' => $error]]);
            $send(['bundle' => $with(["$resource.applications.0.previews" => []], $other($f->bundle, $ip, "claim$ip[-1]"))], 201);
        }
        $call->outside();

        // The server exists already
        $new = $with(["$resource.applications.0.previews" => []], $other($f->bundle, '10.88.0.18', 'new'));
        $uuid = data_get($new, 'server.uuid');
        $existing = Server::factory()->create(['uuid' => $uuid, 'team_id' => $f->team->id, 'name' => 'archive', 'ip' => '10.88.0.18', 'private_key_id' => $f->server->private_key_id]);
        Application::factory()->create(['uuid' => 'archived-app', 'name' => 'archived', 'git_repository' => 'coollabsio/archived', 'git_branch' => 'main', 'environment_id' => $f->environment->id, 'destination_id' => $existing->standaloneDockers()->firstOrFail()->id, 'destination_type' => $f->location['destination_type']]);
        $state = fn (array $metadata) => $existing->fresh()->forceFill(['server_metadata' => $metadata])->save();
        $state(['transfer' => ['status' => 'claimed', 'claim' => ['claim_id' => 'x']]]);
        $send(['bundle' => $new]);
        $state(['transfer' => ['status' => 'transferred']]);
        $send(['bundle' => $new], 422, 'foreign');
        $refuse(['server.ip' => '10.0.0.2']);
        // On Cloud each validation counts, and the archive needs a free slot.
        config()->set('constants.coolify.self_hosted', false);
        Cache::flush();
        InstanceSettings::query()->update(['server_validation_max_failures_per_team' => 1, 'server_validation_max_failures_per_ip' => 5]);
        $f->team->fresh()->update(['custom_server_limit' => 1]);
        $send(['bundle' => $new]);
        $f->team->fresh()->update(['custom_server_limit' => 100]);
        $bad = $with(["$resource.databases.0.type" => 'StandaloneOracle'], $new);
        $send(['bundle' => $bad]);
        $send(['bundle' => $new], 429);
        RateLimiter::clear('server-validation:team:'.$f->team->id);
        config()->set('constants.coolify.self_hosted', true);
        $send(['bundle' => $new], 201);
        Server::withoutEvents(fn () => Server::query()->where('uuid', $uuid)->firstOrFail()->delete());
        $send(['bundle' => $new]);
    },
];
