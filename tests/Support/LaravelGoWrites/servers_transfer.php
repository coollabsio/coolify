<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\DnsProviderZone;
use App\Models\GithubApp;
use App\Models\GithubRunnerConfig;
use App\Models\GithubRunnerExecution;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\IntegrationToken;
use App\Models\ManagedDnsRecord;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\StandaloneDocker;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\RateLimiter;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** Check whether this instance can import a server, and mark a server as transferred to another instance. */
return [
    'fixtures' => function (object $f): void {
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key', 'name' => 'Key']);
        $number = 10;
        foreach (['moved' => $f, 'again' => $f, 'plain' => $f, 'archive' => $f, 'gone' => $f, 'theirs' => $f->other] as $name => $owner) {
            $server = Server::factory()->create(['uuid' => "store-$name", 'team_id' => $owner->team->id, 'name' => $name, 'ip' => '10.0.1.'.$number++, 'private_key_id' => $key->id]);
            $server->settings->update(['is_reachable' => true, 'is_usable' => true, 'is_sentinel_enabled' => true]);
            $f->servers[$name] = $server;
        }
        $state = fn (string $name, array $metadata) => $f->servers[$name]->forceFill(['server_metadata' => $metadata])->save();
        foreach (['archive', 'theirs'] as $name) {
            $state($name, ['transfer' => ['status' => 'transferred']]);
        }
        $state('again', ['os' => 'debian', 'transfer' => ['status' => 'exported', 'export_id' => 'old-export', 'claimed_by_marker' => true, 'finish' => ['a' => 1], 'taken_back_at' => 'x', 'owner_marker_conflict' => true, 'parked_dns_record_ids' => [99]], 'migration' => ['status' => 'running']]);
        Server::withoutEvents(fn () => $f->servers['gone']->delete());

        // The server has its own DNS record, and an application, a preview and a service with records.
        $place = ['environment_id' => $f->environment->id, 'destination_id' => $f->servers['moved']->standaloneDockers()->firstOrFail()->id, 'destination_type' => StandaloneDocker::class];
        $app = Application::factory()->create($place + ['uuid' => 'moved-app', 'name' => 'moved app']);
        $preview = ApplicationPreview::forceCreate(['uuid' => 'moved-preview', 'application_id' => $app->id, 'pull_request_id' => 7, 'pull_request_html_url' => '', 'fqdn' => 'https://7.example.com']);
        $service = Service::factory()->create($place + ['uuid' => 'moved-service', 'name' => 'moved service', 'server_id' => $f->servers['moved']->id]);
        $web = ServiceApplication::forceCreate(['service_id' => $service->id, 'uuid' => 'moved-web', 'name' => 'web', 'image' => 'nginx', 'status' => 'running']);
        $integration = IntegrationToken::forceCreate(['uuid' => 'store-cloudflare', 'team_id' => $f->team->id, 'provider' => 'cloudflare', 'name' => 'Cloudflare', 'token' => 'store-secret', 'capabilities' => ['dns']]);
        $zone = DnsProviderZone::forceCreate(['uuid' => 'store-zone', 'integration_token_id' => $integration->id, 'provider_zone_id' => 'cf-zone', 'name' => 'example.com']);
        $dns = function (string $name, bool $owned, Model ...$owners) use ($f, $zone, $integration): void {
            $record = ManagedDnsRecord::forceCreate(['uuid' => "record-$name", 'team_id' => $f->team->id, 'integration_token_id' => $integration->id, 'dns_provider_zone_id' => $zone->id, 'provider_record_id' => $name, 'type' => 'A', 'name' => "$name.example.com", 'content' => '192.0.2.1', 'owned' => $owned]);
            foreach ($owners as $owner) {
                $record->addReference($owner);
            }
        };
        $dns('app', true, $app, $preview);
        $dns('shared', true, $web, $f->application);
        $dns('foreign', false, $web);
        $dns('stays', true, $f->application);

        $github = GithubApp::forceCreate(['uuid' => 'system-github', 'name' => 'System', 'team_id' => 0, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_system_wide' => true]);
        GithubApp::forceCreate(['uuid' => 'team-github', 'name' => 'Team', 'team_id' => $f->team->id, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        GitlabApp::forceCreate(['uuid' => 'system-gitlab', 'name' => 'System', 'team_id' => 0, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'is_system_wide' => true]);
        foreach (['moved', 'plain'] as $name) {
            GithubRunnerConfig::forceCreate(['uuid' => "config-$name", 'server_id' => $f->servers[$name]->id, 'github_app_id' => $github->id, 'labels' => ['coolify'], 'is_enabled' => true, 'docker_mode' => 'dind']);
        }
        foreach (['queued', 'provisioning', 'idle', 'running', 'completed'] as $job => $status) {
            GithubRunnerExecution::forceCreate(['uuid' => "runner-$status", 'server_id' => $f->servers['moved']->id, 'github_app_id' => $github->id, 'trigger_workflow_job_id' => 1000 + $job, 'status' => $status, 'labels' => ['coolify'], 'repository_full_name' => 'acme/shop', 'queued_at' => '2025-01-01 00:00:00', 'completed_at' => $status === 'running' ? '2025-01-02 00:00:00' : null]);
        }

        $f->tokens['importer'] = $f->user->createToken('importer', ['write', 'deploy'], teamId: $f->team->id)->plainTextToken;
        $token = $f->user->createToken('server', ['read', 'write', 'deploy'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->servers['plain']->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        // A port on this host that is open during the calls, and one that is closed.
        [$open, $closed] = [stream_socket_server('tcp://127.0.0.1:0'), stream_socket_server('tcp://127.0.0.1:0')];
        $f->open = (int) substr(strrchr(stream_socket_get_name($open, false), ':'), 1);
        $f->closed = (int) substr(strrchr(stream_socket_get_name($closed, false), ':'), 1);
    },
    'run' => function (object $f, Calls $call): void {
        config()->set('constants.coolify.self_hosted', true);
        $listener = stream_socket_server("tcp://127.0.0.1:$f->open") ?: throw new RuntimeException('The SSH port is in use.');
        $check = fn (array $query, int $status = 422, string $role = 'importer') => $call('GET', '/api/v1/servers/import/check?'.http_build_query($query), null, $status, $role);
        $new = ['server_uuid' => 'new', 'ip' => '127.0.0.1', 'port' => $f->open];

        // Import check
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'write' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedElsewhere' => 403, 'server' => 403, 'foreign' => 200, 'root' => 200, 'importer' => 200] as $role => $status) {
            $check($new, $status, $role);
        }
        foreach ([
            [], ['server_uuid' => ''], ['server_uuid' => ['a']] + $new, ['ip' => 'a b'] + $new, ['port' => 0] + $new, ['port' => 65536] + $new, ['port' => 'x'] + $new,
            ['schema_version' => 'x'] + $new, ['system_github_apps' => 'x'] + $new, ['system_gitlab_apps' => array_fill(0, 101, 'a')] + $new, ['system_github_apps' => [str_repeat('a', 65), ['b']]] + $new,
        ] as $query) {
            $check($query);
        }
        $check($new + ['schema_version' => 1, 'extra' => 1], 200);
        $check($new + ['schema_version' => 2]);
        $check($new + ['schema_version' => ''], 200);
        $check(['port' => '', 'ip' => 'nothing.invalid'] + $new);
        $check(['port' => $f->closed] + $new);
        $check($new + ['system_github_apps' => ['system-github', 'team-github', 'none', 'none'], 'system_gitlab_apps' => ['x' => 'system-gitlab', 'y' => 'system-github']], 200);
        $call('GET', '/api/v1/servers/import/check', $new, 422, 'importer');
        foreach (['plain', 'archive', 'gone', 'theirs'] as $name) {
            $check(['server_uuid' => "store-$name"] + $new, $name === 'archive' ? 200 : 422);
        }
        $f->servers['plain']->fresh()->update(['ip' => '127.0.0.1', 'port' => $f->open]);
        $check($new);
        $f->servers['plain']->fresh()->update(['ip' => '10.0.1.12', 'port' => 22]);
        $f->servers['archive']->fresh()->update(['ip' => '127.0.0.1', 'port' => $f->open]);
        $check($new);
        $check(['server_uuid' => 'store-archive'] + $new, 200);
        $f->servers['archive']->fresh()->update(['ip' => '10.0.1.13', 'port' => 22]);

        // On Coolify Cloud the check reaches only public addresses, and each check counts.
        config()->set('constants.coolify.self_hosted', false);
        Cache::flush();
        InstanceSettings::query()->update(['server_validation_max_failures_per_team' => 5, 'server_validation_max_failures_per_ip' => 2]);
        foreach (['127.0.0.1', '10.0.0.1', '169.254.169.254', '::1'] as $ip) {
            $check(['ip' => $ip, 'server_uuid' => 'store-archive'] + $new);
        }
        foreach ([422, 429] as $status) {
            $check(['ip' => '127.0.0.1', 'server_uuid' => 'store-archive'] + $new, $status);
        }
        RateLimiter::clear('server-validation:team:'.$f->team->id);
        config()->set('constants.coolify.self_hosted', true);

        // Transfer
        $path = fn (string $name): string => "/api/v1/servers/store-$name/transfer/complete";
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'scopedElsewhere' => 403, 'foreign' => 404] as $role => $status) {
            $call('POST', $path('plain'), [], $status, $role);
        }
        $call('POST', $path('missing'), [], 404, 'write');
        $call('POST', $path('theirs'), [], 404, 'write');
        $call('POST', $path('moved'), [], 403, 'server');
        foreach ([
            ['export_id' => 5], ['export_id' => ['a']], ['target_instance_url' => ['a']], ['target_instance_url' => 'coolify'], ['target_instance_url' => ' / '], ['target_instance_url' => 'http://coolify.example.com'],
            ['target_instance_url' => 'ftp://coolify.example.com'], ['target_instance_url' => 'https://localhost'], ['target_instance_url' => 'https://10.0.0.1'],
            ['target_instance_url' => 'https://169.254.169.254/'],
        ] as $body) {
            $call('POST', $path('plain'), $body, 422, 'write');
        }
        $call('POST', $path('moved'), ['export_id' => 'export', 'target_instance_url' => ' https://coolify.example.com/path// ', 'uuid' => 'store-plain'], 200, 'write');
        $call('POST', $path('again').'?target_instance_url=', null, 200, 'write');
        $call('POST', $path('again').'?export_id=new', '{"target_instance_url":', 200, 'root');
        $call('POST', $path('plain'), null, 403, 'server');
        $call('POST', $path('plain'), ['uuid' => 'store-again'], 200, 'write');

        $f->instanceServer = Server::factory()->create(['id' => 0, 'uuid' => 'root-server', 'team_id' => 0, 'name' => 'localhost', 'ip' => 'host.docker.internal']);
        $call('POST', '/api/v1/servers/root-server/transfer/complete', [], 422, 'instance');
        fclose($listener);
    },
];
