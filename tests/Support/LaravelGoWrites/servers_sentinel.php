<?php

use App\Models\Server;
use App\Models\Subscription;
use Illuminate\Support\Facades\Cache;
use Tests\Support\LaravelGoWrites\Support\Calls;

/** Reports that the Sentinel agent of a server pushes. */
return [
    'fixtures' => function (object $f): void {
        $f->down = Server::factory()->create(['uuid' => 'store-down', 'team_id' => $f->team->id, 'name' => 'down', 'ip' => '10.0.0.3']);
        $f->rootServer = Server::factory()->create(['uuid' => 'root-server', 'team_id' => 0, 'name' => 'root server', 'ip' => '10.0.0.4']);
        $f->rootServer->settings->update(['is_reachable' => true, 'is_usable' => true]);
        Server::query()->update(['sentinel_updated_at' => '2026-01-01 00:00:00']);
        $f->sentinels = [];
        foreach ([$f->server, $f->down, $f->rootServer] as $server) {
            $f->sentinels[$server->uuid] = $server->settings->fresh()->sentinel_token;
        }
        $f->gone = encrypt(json_encode(['server_uuid' => 'gone']));
        $f->odd = ['number' => encrypt(5), 'text' => encrypt('text'), 'empty' => encrypt(json_encode(['server_uuid' => ''])), 'list' => encrypt('[1]'), 'plain' => encrypt('{"server_uuid":"store-server"}', false),
            'old' => encrypt(json_encode(['server_uuid' => $f->server->uuid]))];
    },
    'run' => function (object $f, Calls $call): void {
        config()->set('constants.coolify.self_hosted', true);
        Cache::flush();
        $push = fn (?string $token, array|string|null $body, int $status, array $headers = [], string $query = '') => $call('POST', "/api/v1/sentinel/push$query", $body, $status, 'anonymous', ($token === null ? [] : ['Authorization' => $token]) + $headers);
        $problem = fn (Server $server, ?string $expected) => expect(Cache::get("sentinel:push-problem:$server->id"))->toBe($expected);
        $container = ['name' => 'app-1', 'state' => 'running', 'health_status' => 'healthy', 'restart_count' => 0, 'labels' => (object) []];
        $report = ['containers' => [$container], 'filesystem_usage_root' => ['used_percentage' => '41.5']];
        $token = 'Bearer '.$f->sentinels[$f->server->uuid];

        // Tokens
        $push(null, $report, 401);
        $push(null, $report, 401);
        $push('0', $report, 401);
        foreach (['Bearer x', 'Bearer ', 'Basic eDp5', ...array_map(fn (string $odd): string => "Bearer $odd", $f->odd)] as $value) {
            Cache::flush();
            $push($value, $report, 401);
        }
        $problem($f->server, 'Coolify rejected the push: the Sentinel token does not match. Sync Sentinel to apply the current token.');
        $push("Bearer $f->gone", $report, 410);
        $push("Bearer {$f->tokens['root']}", $report, 401);
        $push('Bearer '.$f->sentinels['store-down'], $report, 401);
        $push('Bearer '.$f->sentinels['store-down'], $report, 401);
        $problem($f->down, 'Coolify rejected the push: the server is marked unreachable, not usable, or disabled. Validate the server connection.');

        // Reports
        foreach ([null, '{"containers":', [], ['containers' => null], ['containers' => 'x'], ['containers' => 5]] as $body) {
            $push($token, $body, 422);
        }
        $problem($f->server, 'Coolify rejected the push: the payload is not valid.');
        $push($token, $report, 200);
        $problem($f->server, null);
        $push($token, $report, 200);
        $push($token, ['containers' => [['state' => 'exited'] + $container]] + $report, 200, ['X-Sentinel-Version' => '99.0.0']);
        expect(Cache::get("sentinel:reported-version:{$f->server->id}"))->toBe('99.0.0');
        $push($token, ['containers' => []], 200, ['X-Sentinel-Version' => 'nightly']);
        $push(substr($token, 7), ['containers' => [], 'snapshot' => ['complete' => false]], 200);
        $push($token, null, 200, [], '?containers[]=x');

        // Coolify Cloud
        config()->set('constants.coolify.self_hosted', false);
        $push($token, $report, 402);
        $push($token, $report, 402);
        $problem($f->server, 'Coolify rejected the push: the subscription of this team is not active.');
        $push('Bearer '.$f->sentinels['root-server'], $report, 200);
        $subscription = Subscription::factory()->create(['team_id' => $f->team->id, 'stripe_invoice_paid' => false]);
        $push($token, $report, 402);
        $subscription->update(['stripe_invoice_paid' => true]);
        $push($token, $report, 200);
    },
];
