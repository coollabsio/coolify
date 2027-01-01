<?php

use App\Models\AuditEvent;

return static function (object $f, Closure $get): void {
    $path = '/api/v1/audit-events';
    $audit = [
        'team_id' => $f->team->id,
        'event' => 'api.project.updated',
        'source' => 'api',
        'action' => 'updated',
        'actor_type' => 'api_token',
        'actor_id' => $f->user->id,
        'actor_name' => 'Audit fixture',
        'resource_type' => 'project',
        'resource_uuid' => $f->project->uuid,
        'resource_name' => 'Display name',
        'description' => 'Changed project',
        'created_at' => '2026-01-02 12:00:00',
    ];
    $first = AuditEvent::factory()->create($audit);
    $last = AuditEvent::factory()->create($audit + [
        'actor_email' => 'auditor@example.test',
        'actor_token_id' => 42,
        'actor_token_name' => 'audit test',
        'ip_address' => '192.0.2.10',
        'user_agent' => 'Audit client',
        'metadata' => ['changed_fields' => ['name']],
        'changes' => ['name' => ['old' => null, 'new' => 'Café']],
    ]);
    AuditEvent::factory()->create(['source' => 'ui', 'description' => 'Filtered out'] + $audit);
    AuditEvent::factory()->create(['team_id' => null] + $audit);
    AuditEvent::factory()->create(['team_id' => $f->other->team->id] + $audit);

    $query = $path.'?source=api&action=updated&search=Audit%20fixture';
    $get($query, 200)->assertJsonCount(2)->assertHeader('X-Total-Count', '2')
        ->assertJsonPath('0.id', $last->id)
        ->assertJsonMissingPath('0.actor_email')->assertJsonMissingPath('0.actor_token_id')
        ->assertJsonMissingPath('0.actor_token_name')->assertJsonMissingPath('0.ip_address')
        ->assertJsonMissingPath('0.user_agent')->assertJsonMissingPath('0.changes')->assertJsonMissingPath('0.metadata');
    $get($query.'&per_page=1&page=2', 200)->assertJsonPath('0.id', $first->id)->assertHeader('X-Total-Count', '2');
    $get($query.'&per_page=1&page=3', 200)->assertJsonCount(0)->assertHeader('X-Total-Count', '2');
    $get($query, 200, 'foreign')->assertJsonCount(1)->assertJsonPath('0.team_id', $f->other->team->id);
    $get($query, 200, 'root')->assertJsonPath('0.changes.name.new', 'Café')->assertJsonPath('1.changes', null);
    $email = $path.'?search=auditor%40example.test';
    $get($email, 200)->assertJsonCount(0)->assertHeader('X-Total-Count', '0');
    $get($email, 200, 'sensitive')->assertJsonCount(1)
        ->assertJsonPath('0.actor_email', 'auditor@example.test')
        ->assertJsonPath('0.metadata.changed_fields.0', 'name')->assertJsonPath('0.changes.name.old', null);

    $get($path, 401, 'anonymous');
    foreach (['member', 'write', 'project', 'application', 'server'] as $role) {
        $get($path, 403, $role);
    }
    $get($path.'?per_page=101&page=0&source=invalid&action='.str_repeat('a', 256), 422)
        ->assertJsonValidationErrors(['per_page', 'page', 'source', 'action']);
    $get($path.'?search[]=nested&source[]=api&per_page=01&page=bad', 422)
        ->assertJsonValidationErrors(['search', 'source', 'per_page', 'page']);
};
