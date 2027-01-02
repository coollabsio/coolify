<?php

/**
 * Runs scenarios.yaml through the PHP parsers for compare-laravel-go-compose,
 * which copies this file into the tests of a temporary copy of the repository.
 * trace.php records the calls, so this test has no assertions of its own.
 */

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Bus;
use Illuminate\Support\Facades\Queue;
use Symfony\Component\Yaml\Yaml;

uses(RefreshDatabase::class);

beforeEach(function () {
    Bus::fake();
    Queue::fake();
    Server::flushIdentityMap();
    InstanceSettings::forceCreate(['id' => 0]);
});

it('runs scenario', function (array $steps) {
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id, 'name' => 'scenario-server', 'ip' => '10.0.0.1']);
    $destination = StandaloneDocker::where('server_id', $server->id)->first() ?? StandaloneDocker::factory()->create(['server_id' => $server->id]);
    $project = Project::factory()->create(['team_id' => $team->id, 'name' => 'Scenario Project']);
    $environment = Environment::where('project_id', $project->id)->first() ?? Environment::factory()->create(['project_id' => $project->id]);
    SharedEnvironmentVariable::create([
        'key' => 'SHARED_KEY', 'value' => '/srv/shared', 'type' => 'environment',
        'team_id' => $team->id, 'project_id' => $project->id, 'environment_id' => $environment->id,
    ]);
    $attributes = [
        'name' => 'scenario', 'environment_id' => $environment->id, 'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(), 'docker_compose_raw' => $steps[0]['compose'],
    ];
    $resource = ($steps[0]['application'] ?? false)
        ? Application::factory()->create($attributes + ['build_pack' => 'dockercompose', 'git_branch' => 'main', 'preview_url_template' => '{{pr_id}}.{{domain}}'])
        : Service::factory()->create($attributes + ['server_id' => $server->id]);
    $resource->forceFill(['uuid' => 'scenario0000000000000001', 'compose_parsing_version' => getenv('COMPOSE_VERSION')])->save();

    foreach ($steps as $step) {
        composeScenarioChange($resource->fresh(), $server, $step);
        try {
            $previewId = null;
            if (isset($step['preview'])) {
                ['pull_request_id' => $number] = $preview = $step['preview'];
                $row = ApplicationPreview::create([
                    'application_id' => $resource->id, 'pull_request_html_url' => "https://github.com/example/repository/pull/{$number}",
                ] + array_diff_key($preview, ['keep' => 0, 'without' => 0]));
                $previewId = $row->id;
                $row->generate_preview_fqdn_compose($preview['without'] ?? false, $preview['keep'] ?? false);
            }
            isset($step['pull_request'])
                ? $resource->fresh()->parse(pull_request_id: $step['pull_request'], preview_id: $previewId)
                : $resource->fresh()->parse();
        } catch (Throwable) {
            // The record has the error.
        }
        try {
            validateDockerComposeForInjection((string) $resource->fresh()->docker_compose_raw);
        } catch (Exception) {
            // The record has the error.
        }
    }
    expect(true)->toBeTrue();
})->with(fn () => array_map(fn (array $steps) => [$steps], Yaml::parseFile(__DIR__.'/scenarios.yaml') + composeScenarioReferences() + composeScenarioTemplates()));

it('validates the templates', function () {
    foreach (glob(base_path('templates/compose/*.y*ml')) as $template) {
        try {
            validateDockerComposeForInjection(file_get_contents($template));
        } catch (Exception) {
            // The record has the error.
        }
    }
    expect(true)->toBeTrue();
});

/**
 * Each service of the reference files alone, as a service and as an application. The legacy
 * parser refuses some of them, which ends the parse of the whole file.
 */
function composeScenarioReferences(): array
{
    $cases = [];
    foreach (['service', 'application'] as $file) {
        $compose = file_get_contents(__DIR__."/../Fixtures/parser/{$file}-reference.yaml");
        [$start, $services, $end] = preg_split('/^services:\n|^(?=volumes:)/m', $compose);
        foreach (preg_split('/^(?=  [\w.-]+:)/m', $services, flags: PREG_SPLIT_NO_EMPTY) as $service) {
            if (preg_match('/^  ([\w.-]+):/', $service, $match)) {
                $alone = "services:\n{$service}{$end}";
                $cases["{$file} reference {$match[1]}"] = [
                    ['compose' => $alone], [],
                    ['proxy' => 'CADDY', 'server' => ['generate_exact_labels' => true, 'logdrain_type' => 'custom'], 'attributes' => ['is_container_label_escape_enabled' => false]],
                    ['proxy' => 'TRAEFIK', 'attributes' => ['include_coolify_default_variables' => false]],
                ];
                $cases["{$file} reference {$match[1]} as an application"] = composeScenarioApplication($alone, [$match[1]]);
            }
        }
    }

    return $cases;
}

/** ServiceParserReferenceTest parses the templates as services. */
function composeScenarioTemplates(): array
{
    $cases = [];
    foreach (glob(__DIR__.'/../../templates/compose/*.y*ml') as $template) {
        $compose = file_get_contents($template);
        $cases['application template '.basename($template)] = composeScenarioApplication($compose, array_keys(Yaml::parse($compose)['services']));
    }

    return $cases;
}

function composeScenarioApplication(string $compose, array $names): array
{
    $domains = array_fill_keys($names, ['domain' => 'https://www.example.com:3000/api,http://example.org', 'redirect' => 'non-www']);

    return [
        ['application' => true, 'compose' => $compose], [],
        ['pull_request' => 7, 'preview' => ['pull_request_id' => 7]],
        ['attributes' => ['docker_compose_domains' => json_encode($domains)], 'settings' => ['connect_to_docker_network' => true, 'is_log_drain_enabled' => true], 'server' => ['logdrain_type' => 'custom']],
        ['pull_request' => 8, 'preview' => ['pull_request_id' => 8]],
    ];
}

function composeScenarioChange(Service|Application $resource, Server $server, array $step): void
{
    if (isset($step['compose'])) {
        $resource->docker_compose_raw = $step['compose'];
    }
    $resource->forceFill($step['attributes'] ?? [])->save();
    if (isset($step['settings'])) {
        composeScenarioFill($resource->settings, $step['settings']);
    }
    $server->settings->update($step['server'] ?? []);
    if (isset($step['proxy'])) {
        $server->proxy->set('type', $step['proxy']);
        $server->save();
    }
    foreach ($step['variables'] ?? [] as $variable) {
        $keys = ['key' => $variable['key'], 'resourceable_type' => $resource::class, 'resourceable_id' => $resource->id];
        $row = EnvironmentVariable::where($keys)->first() ?? EnvironmentVariable::create($keys + ['value' => 'x']);
        composeScenarioFill($row, $variable);
    }
    foreach ($step['parts'] ?? [] as $name => $attributes) {
        composeScenarioFill($resource->applications()->firstOrCreate(['name' => $name]), $attributes);
    }
    foreach ($step['domains'] ?? [] as $name => $domains) {
        $part = $resource->applications()->where('name', $name)->firstOrFail();
        try {
            composeTraceSaveDomains($part, $domains);
            updateCompose($part->fresh());
        } catch (Exception) {
            // The record has the error.
        }
    }
}

/** Sets columns without the model events, as rows of an older version have them. */
function composeScenarioFill(Model $row, array $attributes): void
{
    Model::withoutEvents(fn () => $row->forceFill($attributes)->save());
}
