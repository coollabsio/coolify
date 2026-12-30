<?php

use App\Http\Middleware\HandleInertiaRequests;
use App\Http\Middleware\PreventRequestsDuringMaintenance;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Models\User;
use App\Services\TemplateUpdateChecker;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Once;

uses(RefreshDatabase::class);

/*
 * The Template section of a service in the Svelte UI (project.service.template): review, apply, edit, dismiss, and
 * restore through its endpoints, and the template update banner and menu mark of the service pages.
 */

beforeEach(function () {
    $this->withoutMiddleware(PreventRequestsDuringMaintenance::class);
    InstanceSettings::forceCreate(['id' => 0]);

    $this->team = Team::factory()->create(['show_boarding' => false]);
    $this->user = User::factory()->create();
    $this->team->members()->attach($this->user, ['role' => 'owner']);
    $this->actingAs($this->user);
    session(['currentTeam' => $this->team]);

    $server = Server::factory()->create(['team_id' => $this->team->id]);
    $destination = StandaloneDocker::where('server_id', $server->id)->firstOrFail();
    $project = Project::factory()->create(['team_id' => $this->team->id]);
    $environment = Environment::factory()->create(['project_id' => $project->id]);

    Cache::flush();
    Once::flush();
    Cache::forever(service_templates_cache_key(), [
        'fetched_at' => now()->toIso8601String(),
        'json' => json_encode(['demo' => ['compose' => base64_encode("services:\n  app:\n    image: nginx:2\n")]]),
    ]);

    $this->service = Service::factory()->create([
        'service_type' => 'demo',
        'environment_id' => $environment->id,
        'server_id' => $server->id,
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
        'docker_compose_raw' => "services:\n  app:\n    image: nginx:1\n",
        'compose_parsing_version' => '5',
        'template_reference_hash' => 'stale',
    ]);
    $this->base = "/project/{$project->uuid}/environment/{$environment->uuid}/service/{$this->service->uuid}";
});

function serviceTemplatePage(string $path): array
{
    return test()->withHeaders([
        'X-Inertia' => 'true',
        'X-Inertia-Version' => (string) app(HandleInertiaRequests::class)->version(request()),
    ])->get(test()->base.$path.'?ui=svelte')->assertOk()->json('props');
}

it('shows the changes of the latest template and applies the selected hunk', function () {
    $props = serviceTemplatePage('/template')['sectionProps'];
    expect($props['updateAvailable'])->toBeTrue()
        ->and($props['hunks'])->toHaveCount(1)
        ->and(collect($props['hunks'][0]['lines'])->where('type', 'add')->pluck('text')->all())->toBe(['    image: nginx:2']);

    $this->postJson($this->base.'/template/apply', ['reviewedHash' => $props['reviewedHash'], 'accepted' => [0]])
        ->assertOk()
        ->assertJsonPath('reset', true)
        ->assertJsonPath('toasts.0.type', 'success');

    $service = $this->service->fresh();
    expect($service->docker_compose_raw)->toContain('nginx:2')
        ->and(TemplateUpdateChecker::updateAvailable($service))->toBeFalse()
        ->and($service->templateRevisions()->first()->docker_compose_raw)->toContain('nginx:1');
});

it('refuses to apply once the template changed after the review', function () {
    $this->postJson($this->base.'/template/apply', ['reviewedHash' => 'an-older-version', 'accepted' => [0]])
        ->assertOk()
        ->assertJsonPath('toasts.0.type', 'error');

    expect($this->service->fresh()->docker_compose_raw)->toContain('nginx:1');
});

it('seeds the editor from the selection and saves the edited compose', function () {
    $hash = serviceTemplatePage('/template')['sectionProps']['reviewedHash'];

    $this->postJson($this->base.'/template/seed', ['accepted' => [0]])->assertOk()
        ->assertJsonPath('content', "services:\n  app:\n    image: nginx:2\n");

    $this->postJson($this->base.'/template/apply-editor', ['reviewedHash' => $hash, 'content' => "services:\n  app:\n    image: nginx:3\n"])
        ->assertOk()->assertJsonPath('toasts.0.type', 'success');
    expect($this->service->fresh()->docker_compose_raw)->toContain('nginx:3');
});

it('rejects an edited compose that is not valid without saving', function () {
    $hash = serviceTemplatePage('/template')['sectionProps']['reviewedHash'];

    $this->postJson($this->base.'/template/apply-editor', ['reviewedHash' => $hash, 'content' => "services:\n  'app;id':\n    image: nginx:2\n"])
        ->assertOk()->assertJsonPath('toasts.0.type', 'error');
    expect($this->service->fresh()->docker_compose_raw)->toContain('nginx:1')
        ->and($this->service->templateRevisions()->count())->toBe(0);
});

it('restores a revision of the service and not one of another service', function () {
    $hash = serviceTemplatePage('/template')['sectionProps']['reviewedHash'];
    $this->postJson($this->base.'/template/replace-all', ['reviewedHash' => $hash])->assertOk();
    $revision = $this->service->templateRevisions()->firstOrFail();

    $other = Service::factory()->create(['environment_id' => $this->service->environment_id, 'server_id' => $this->service->server_id,
        'destination_id' => $this->service->destination_id, 'destination_type' => $this->service->destination_type]);
    $foreign = $other->templateRevisions()->create(['docker_compose_raw' => "services:\n  x:\n    image: evil\n"]);
    $this->postJson($this->base.'/template/restore', ['revisionId' => $foreign->id])->assertOk()->assertJsonPath('toasts.0.type', 'error');
    expect($this->service->fresh()->docker_compose_raw)->toContain('nginx:2');

    $this->postJson($this->base.'/template/restore', ['revisionId' => $revision->id])->assertOk()->assertJsonPath('toasts.0.type', 'success');
    expect($this->service->fresh()->docker_compose_raw)->toContain('nginx:1');
});

it('shows the banner and the menu mark on other service pages until the update is dismissed', function () {
    $layout = serviceTemplatePage('/domains')['layout'];
    $template = collect($layout['menu'])->flatMap(fn (array $group) => $group['items'])->firstWhere('key', 'project.service.template');
    expect($layout['templateUpdate']['href'])->toBe($this->base.'/template')
        ->and($template['attention'])->toBe('Template update available');
    expect(serviceTemplatePage('/template')['layout']['templateUpdate'])->toBeNull();

    $this->postJson($this->base.'/template/dismiss')->assertOk()->assertJsonPath('toasts.0.type', 'success');

    expect(serviceTemplatePage('/domains')['layout']['templateUpdate'])->toBeNull();
});

it('forbids a team member from changing the compose', function () {
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member']);
    $this->actingAs($member);

    $this->postJson($this->base.'/template/replace-all', ['reviewedHash' => TemplateUpdateChecker::currentHash('demo')])->assertForbidden();
    $this->postJson($this->base.'/template/dismiss')->assertForbidden();
    expect($this->service->fresh()->docker_compose_raw)->toContain('nginx:1');
});

it('shows the compose files only to users with write access', function () {
    $this->service->templateRevisions()->create(['docker_compose_raw' => "services:\n  app:\n    image: nginx:0\n"]);
    $member = User::factory()->create();
    $this->team->members()->attach($member, ['role' => 'member']);
    $this->actingAs($member);
    session(['currentTeam' => $this->team]);

    $props = serviceTemplatePage('/template')['sectionProps'];

    expect($props['composeHidden'])->toBeTrue()
        ->and($props['updateAvailable'])->toBeTrue()
        ->and([$props['currentCompose'], $props['latestCompose'], $props['hunks'], $props['revisions']])->toBe(['', '', [], []]);
    $this->postJson($this->base.'/template/seed', ['accepted' => []])->assertForbidden();
});

it('does not store a refused compose file of a service without a configuration hash', function () {
    $this->service->forceFill(['config_hash' => null])->saveQuietly();
    $compose = $this->service->docker_compose_raw;

    $this->postJson($this->base.'/configuration', [
        'name' => 'Changed name',
        'dockerComposeRaw' => "services:\n  app:\n    image: nginx:1\n    volumes:\n      - '/tmp/\$(id):/data'\n",
        'connectToDockerNetwork' => false,
    ])->assertOk()->assertJsonPath('toasts.0.type', 'error');

    $service = $this->service->fresh();
    expect($service->docker_compose_raw)->toBe($compose)
        ->and($service->name)->toBe($this->service->name)
        ->and($service->config_hash)->not->toBeNull();
});
