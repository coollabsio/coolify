<?php

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\ApplicationPreview;

return static function (object $f, Closure $get): void {
    $base = '/api/v1/deployments';
    $history = "$base/applications/{$f->application->uuid}";
    $get($base, 401, 'anonymous');
    $get($base, 403, 'deploy');
    $get($base, 200)->assertJsonCount(0);
    $get("$base/missing", 404);
    $get("$base/0", 400);
    $get($history, 404, 'foreign');

    $deployment = static function ($team, string $status) {
        return ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate([
            'application_id' => $team->application->id,
            'deployment_uuid' => new_public_id(),
            'server_id' => $team->server->id,
            'status' => $status,
            'logs' => 'captured output',
            'configuration_snapshot' => ['example' => 'private'],
            'configuration_diff' => ['added' => 'fixture'],
            'created_at' => '2025-01-01 01:00:00',
            'finished_at' => $status === 'finished' ? '2025-01-01 01:00:10' : null,
            'scan_gate_result' => ['passed' => true],
        ]));
    };
    $queued = $deployment($f, 'queued');
    $finished = $deployment($f, 'finished');
    $foreign = $deployment($f->other, 'in_progress');
    $detail = "$base/{$queued->deployment_uuid}";
    $get($base, 200)->assertJsonCount(1)
        ->assertJsonPath('0.deployment_uuid', $queued->deployment_uuid)->assertJsonMissingPath('0.logs');
    $get($detail, 200, 'application')->assertJsonMissingPath('logs');
    $get($detail, 200, 'sensitive')->assertJsonPath('logs', 'captured output')
        ->assertJsonMissingPath('configuration_diff')->assertJsonMissingPath('configuration_snapshot');
    $get("$base/{$foreign->deployment_uuid}", 404);
    $sibling = clone $f;
    $sibling->application = Application::factory()->create([
        'environment_id' => $f->environment->id,
        'destination_id' => $f->destination->id,
        'destination_type' => $f->destination->getMorphClass(),
    ]);
    $hidden = $deployment($sibling, 'in_progress');
    $get($base, 200, 'application')->assertJsonCount(1)->assertJsonPath('0.deployment_uuid', $queued->deployment_uuid);
    $get("$base/{$hidden->deployment_uuid}", 404, 'application');
    $get("$base/applications/{$sibling->application->uuid}", 404, 'application');
    $get($history.'?take=1', 200)->assertJsonPath('count', 2)
        ->assertJsonPath('deployments.0.deployment_uuid', $finished->deployment_uuid)
        ->assertJsonMissingPath('deployments.0.logs');
    $get($history.'?page=2&per_page=1&take=0', 200, 'root')->assertJsonPath('deployments.0.logs', 'captured output');
    $get($history.'?take=0', 422)->assertJsonValidationErrors(['take']);
    $get($history.'?page=0&per_page=101', 422)->assertJsonValidationErrors(['page', 'per_page']);

    $previews = "/api/v1/applications/{$f->application->uuid}/previews";
    $get("/api/v1/applications/{$sibling->application->uuid}/previews", 404, 'application');
    $get($previews, 404, 'foreign');
    $get($previews, 200)->assertJsonCount(0);
    $get("$previews/0", 422);
    $get("$previews/2147483648", 422);
    $get("$previews/3", 404);
    $get($previews.'?page=abc', 422)->assertJsonValidationErrors(['page']);
    foreach ([42, 17] as $pr) {
        ApplicationPreview::forceCreate([
            'application_id' => $f->application->id,
            'pull_request_id' => $pr,
            'pull_request_html_url' => '',
            'docker_compose_domains' => '{"web":{"domain":"https://example.test","redirect":"www"},"api":{}}',
            'is_fork_pull_request' => true,
            'pending_approval_commit' => $pr === 42 ? str_repeat('a', 40) : null,
            'approved_commit' => $pr === 17 ? str_repeat('b', 40) : null,
            'approved_at' => $pr === 17 ? '2025-01-01 01:00:00' : null,
        ]);
    }
    $get($previews.'?per_page=1', 200, 'project')->assertJsonCount(1)->assertHeader('X-Total-Count', 2)
        ->assertJsonPath('0.pull_request_id', 42)->assertJsonPath('0.approval_status', 'waiting_for_approval');
    $get("$previews/17", 200)->assertJsonPath('approval_status', 'approved')
        ->assertJsonPath('docker_compose_domains.0.name', 'web')->assertJsonPath('pull_request_html_url', null);
    $get("$previews/17", 404, 'foreign');
};
