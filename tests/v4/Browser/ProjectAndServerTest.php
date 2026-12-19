<?php

use App\Enums\ProxyStatus;
use App\Enums\ProxyTypes;
use App\Models\Project;
use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

beforeEach(function () {
    $this->stack = seedBrowserResourceStack([
        'projectUuid' => 'project-core-1',
        'projectName' => 'Core Project Alpha',
        'projectDescription' => 'Primary browser project',
        'serverName' => 'localhost',
        'serverDescription' => 'Local testing host',
    ]);

    Project::create([
        'uuid' => 'project-core-2',
        'name' => 'Core Project Beta',
        'description' => 'Secondary browser project',
        'team_id' => 0,
    ]);

    Server::create([
        'uuid' => 'server-core-2',
        'name' => 'remote-web',
        'description' => 'Remote web server',
        'ip' => '10.0.0.50',
        'team_id' => 0,
        'private_key_id' => 1,
        'proxy' => [
            'type' => ProxyTypes::TRAEFIK->value,
            'status' => ProxyStatus::EXITED->value,
        ],
    ]);

    $this->application = createBrowserApplication($this->stack, [
        'uuid' => 'app-core-env',
        'name' => 'Env Listed App',
    ]);
});

it('shows dashboard with projects and servers after login', function () {
    loginAndSkipBoarding();

    $page = visit('/dashboard');

    $page->assertSee('Dashboard')
        ->assertSee('Core Project Alpha')
        ->assertSee('Core Project Beta')
        ->assertSee('localhost')
        ->assertSee('remote-web')
        ->screenshot(filename: 'core-dashboard');
});

it('navigates to project environments page', function () {
    loginAndSkipBoarding();

    $project = $this->stack['project'];
    $page = visit("/project/{$project->uuid}");

    $page->assertSee('Core Project Alpha')
        ->assertSee('environment')
        ->screenshot(filename: 'core-project-environments');
});

it('lists breadcrumb projects by name ignoring case', function () {
    Project::create(['name' => 'alpha', 'team_id' => 0]);
    loginAndSkipBoarding();

    visit("/project/{$this->stack['project']->uuid}")
        ->click('[title="Switch project"]')
        ->assertSee('alpha')
        ->assertScript(<<<'JS'
            () => [...document.querySelectorAll('.listbox-option')]
                .filter(option => option.offsetParent !== null)
                .map(option => option.innerText.trim())
                .join(',')
            JS, 'alpha,Core Project Alpha,Core Project Beta')
        ->screenshot(filename: 'breadcrumb-project-order');
});

it('filters breadcrumb projects by name and resets the search on reopen', function () {
    loginAndSkipBoarding();

    visit("/project/{$this->stack['project']->uuid}")
        ->click('[title="Switch project"]')
        ->assertScript('document.activeElement.placeholder', 'Search projects')
        ->assertSee('Core Project Beta')
        ->fill('[placeholder="Search projects"]', 'LPH')
        ->assertDontSee('Core Project Beta')
        ->fill('[placeholder="Search projects"]', 'ETA')
        ->assertSee('Core Project Beta')
        ->click('[title="Switch project"]')
        ->assertDontSee('Core Project Beta')
        ->click('[title="Switch project"]')
        ->assertValue('[placeholder="Search projects"]', '')
        ->assertSee('Core Project Beta')
        ->screenshot(filename: 'breadcrumb-project-search');
});

it('navigates to environment resources listing applications', function () {
    loginAndSkipBoarding();

    $project = $this->stack['project'];
    $environment = $this->stack['environment'];

    $page = visit("/project/{$project->uuid}/environment/{$environment->uuid}");

    $page->assertSee('Env Listed App')
        ->screenshot(filename: 'core-environment-resources');
});

it('shows server configuration page for owner', function () {
    loginAndSkipBoarding();

    $server = $this->stack['server'];
    $page = visit("/server/{$server->uuid}");

    $page->assertSee('localhost')
        ->assertSee('General')
        ->assertSee('Server overview')
        ->assertSee('Save')
        ->screenshot(filename: 'core-server-configuration');
});

it('shows projects index', function () {
    loginAndSkipBoarding();

    visit('/projects')
        ->assertSee('Core Project Alpha')
        ->assertSee('Core Project Beta')
        ->screenshot(filename: 'core-projects-index');
});

it('shows servers index', function () {
    loginAndSkipBoarding();

    visit('/servers')
        ->assertSee('localhost')
        ->assertSee('remote-web')
        ->screenshot(filename: 'core-servers-index');
});

it('protects core routes when unauthenticated', function () {
    visit('/dashboard')->assertPathIs('/login');
    visit('/projects')->assertPathIs('/login');
    visit('/servers')->assertPathIs('/login');
    visit('/team')->assertPathIs('/login');

    $project = $this->stack['project'];
    visit("/project/{$project->uuid}")->assertPathIs('/login');

    $server = $this->stack['server'];
    visit("/server/{$server->uuid}")->assertPathIs('/login')
        ->screenshot(filename: 'core-unauthenticated-redirect');
});
