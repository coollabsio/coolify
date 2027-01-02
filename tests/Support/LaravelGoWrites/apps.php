<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\IntegrationToken;
use Tests\Support\LaravelGoWrites\Support\Calls;

return [
    'fixtures' => function (object $f): void {
        $app = fn (string $name, array $attributes = []) => Application::factory()->create($attributes + $f->location + ['uuid' => "store-$name", 'name' => $name]);
        $f->plain = $app('plain');
        $f->byMember = $app('by-member');
        $f->byScope = $app('by-scope');
        $f->full = $app('full', ['fqdn' => 'https://full.example.com']);

        $token = IntegrationToken::forceCreate(['team_id' => $f->team->id, 'name' => 'vault', 'provider' => 'infisical', 'capabilities' => ['secrets'], 'token' => 'x', 'uuid' => 'store-vault']);
        $f->full->secretManagerLinks()->forceCreate(['resourceable_type' => $f->full->getMorphClass(), 'resourceable_id' => $f->full->id, 'name' => 'default', 'integration_token_id' => $token->id, 'settings' => []]);
        DB::table('stars')->insert(['starrable_type' => $f->full->getMorphClass(), 'starrable_id' => $f->full->id, 'user_id' => $f->user->id]);
        $preview = ApplicationPreview::forceCreate(['uuid' => 'store-preview', 'application_id' => $f->full->id, 'pull_request_id' => 7, 'pull_request_html_url' => 'https://github.com/a/b/pull/7']);
        $f->preview = $preview;
    },
    'run' => function (object $f, Calls $call): void {
        // Access
        $app = "/api/v1/applications/{$f->application->uuid}";
        foreach (['anonymous' => 401, 'read' => 403, 'deploy' => 403, 'member' => 403, 'foreign' => 404, 'scopedElsewhere' => 404] as $role => $status) {
            $call('DELETE', $app, null, $status, $role);
        }
        $call('DELETE', "/api/v1/applications/{$f->other->application->uuid}", null, 404);
        $call('DELETE', '/api/v1/applications/missing', null, 404);

        // Options from the body and from the query
        $call('DELETE', $app);
        $call('DELETE', $app, null, 404);
        $call('DELETE', "/api/v1/applications/{$f->byMember->uuid}?delete_volumes=false&docker_cleanup=0&delete_backups=1", null, 200, 'granted');
        $call('DELETE', "/api/v1/applications/{$f->byScope->uuid}", ['delete_connected_networks' => false, 'delete_configurations' => 'no', 'delete_backups' => 'true', 'x' => 1], 200, 'scoped');
        $call('DELETE', "/api/v1/applications/{$f->plain->uuid}", '{"delete_volumes":', 200);
        $call('DELETE', "/api/v1/applications/{$f->full->uuid}");
    },
];
