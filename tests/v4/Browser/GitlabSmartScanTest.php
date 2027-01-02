<?php

use App\Models\GitlabApp;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

it('lets the user review and confirm a GitLab template before creating the application', function () {
    $stack = seedBrowserResourceStack();
    GitlabApp::forceCreate([
        'name' => 'Acme GitLab', 'team_id' => 0, 'is_public' => false, 'is_system_wide' => false,
        'api_url' => 'https://1.1.1.1/api/v4', 'html_url' => 'https://1.1.1.1',
        'access_token' => 'test-token', 'refresh_token' => 'test-refresh', 'expires_at' => time() + 3600,
    ]);
    Http::fake([
        '1.1.1.1/api/v4/projects/42/repository/branches*' => Http::response([['name' => 'main']]),
        '1.1.1.1/api/v4/projects*' => Http::response([['id' => 42, 'name' => 'web', 'path_with_namespace' => 'acme/web', 'default_branch' => 'main']]),
    ]);
    fakeRemoteProcesses(['*' => Process::result(json_encode([
        'dockerComposeFiles' => ['compose.yaml'],
        'envFiles' => ['.env.example' => "APP_MODE=demo\nREGION=west"],
    ]))]);

    visit('/login')
        ->fill('email', 'test@example.com')
        ->fill('password', 'password')
        ->click('Login')
        ->assertSee('Dashboard')
        ->navigate(route('project.resource.create', [
            'project_uuid' => $stack['project']->uuid,
            'environment_uuid' => $stack['environment']->uuid,
            'destination' => $stack['destination']->uuid,
            'type' => 'private-gitlab-app',
        ]))
        ->click('Acme GitLab')
        ->click('Load repository')
        ->assertSee('Docker Compose selected')
        ->screenshotElement('form:has-text("Build configuration")', 'gitlab-smart-scan')
        ->click('Review')
        ->assertSee('APP_MODE')
        ->click('Import 2 variables')
        ->assertSee('imported when you continue')
        ->click('Scan again')
        ->assertSee('Review')
        ->assertNoJavaScriptErrors()
        ->screenshot();
});
