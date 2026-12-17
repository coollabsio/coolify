<?php

use App\Actions\Application\LookupGitAppRepository;
use App\Models\EnvironmentConfigLink;
use App\Models\GithubApp;
use App\Models\PrivateKey;
use App\Services\ProjectConfig\AdapterRegistry;
use App\Services\ProjectConfig\ApplyContext;
use App\Services\ProjectConfig\ConfigError;
use App\Services\ProjectConfig\ConfigParser;
use App\Services\ProjectConfig\ConfigPlanner;
use App\Services\ProjectConfig\ConfigResolver;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->fx = projectConfigFixture();
    $link = EnvironmentConfigLink::factory()->create(['environment_id' => $this->fx['environment']->id]);
    $this->ctx = ApplyContext::for($link->fresh(), $this->fx['user']);
    $this->adapter = app(AdapterRegistry::class)->for('application');
    GithubApp::forceCreate([
        'uuid' => 'gh1', 'name' => 'acme-app', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com',
        'team_id' => $this->fx['team']->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $this->fx['team']->id])->id,
    ]);
    app()->instance(LookupGitAppRepository::class, new class extends LookupGitAppRepository
    {
        public function github(GithubApp $githubApp, string $gitRepository): array
        {
            return ['source' => $githubApp, 'repository' => $gitRepository, 'repository_project_id' => 4242];
        }
    });
});

function scalingTestDesired(array $overrides = []): array
{
    return array_replace_recursive([
        'type' => 'application',
        'server' => 'prod-1',
        'source' => ['repository' => 'acme/api', 'branch' => 'main', 'github_app' => 'acme-app'],
        'build' => ['pack' => 'dockerfile'],
        'ports' => ['exposes' => '3000'],
    ], $overrides);
}

/**
 * @return array<string, string> path => message of each plan error
 */
function scalingTestPlanErrors(array $desired): array
{
    $file = ['version' => 1, 'resources' => ['api' => $desired], 'environments' => ['production' => ['branch' => 'main']]];
    $resolved = app(ConfigResolver::class)->forBranch(app(ConfigParser::class)->parse(json_encode($file)), 'main');

    return collect(app(ConfigPlanner::class)->plan($resolved, test()->ctx)->errors)
        ->mapWithKeys(fn (ConfigError $error) => [$error->path => $error->message])
        ->all();
}

it('creates an application with the replicas and load balancer of the file and reads them back', function () {
    $scaling = ['replicas' => 3, 'load_balancer' => ['strategy' => 'client_ip', 'sticky_session' => ['enabled' => true, 'cookie_name' => 'api_lb', 'max_age' => 3600]]];

    $app = $this->adapter->create('api', scalingTestDesired(['scaling' => $scaling]), $this->ctx);

    expect($app->fresh()->replicas)->toBe(3)
        ->and($app->fresh()->load_balancer_strategy->value)->toBe('client_ip')
        ->and($app->fresh()->is_sticky_session_enabled)->toBeTrue()
        ->and($app->fresh()->sticky_session_cookie_name)->toBe('api_lb')
        ->and($app->fresh()->sticky_session_max_age)->toBe(3600)
        ->and($this->adapter->read($app->fresh(), $this->ctx)['scaling'])->toBe($scaling);
});

it('rejects replicas that the Scaling page rejects', function (array $overrides, string $message) {
    expect(scalingTestPlanErrors(scalingTestDesired(['scaling' => ['replicas' => 2], ...$overrides])))
        ->toBe(['resources.api.scaling.replicas' => $message]);
})->with([
    'host port mappings' => [['ports' => ['mappings' => '8080:3000']], 'Only one container can publish a host port. Remove the port mappings to use replicas.'],
    'consistent container name' => [['settings' => ['is_consistent_container_name_enabled' => true]], 'Replicas cannot share one container name. Turn off the consistent container name to use replicas.'],
    'additional servers' => [['additional_servers' => ['prod-1']], 'Replicas run on one server. Remove the additional servers to use replicas.'],
]);

it('rejects an invalid sticky session cookie name', function () {
    expect(scalingTestPlanErrors(scalingTestDesired(['scaling' => ['replicas' => 2, 'load_balancer' => ['sticky_session' => ['cookie_name' => 'Bad Name']]]])))
        ->toHaveKey('resources.api.scaling.load_balancer.sticky_session.cookie_name');
});

it('accepts replicas on one server without host ports', function () {
    expect(scalingTestPlanErrors(scalingTestDesired(['scaling' => ['replicas' => 2]])))->toBe([]);
});
