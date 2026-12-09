<?php

use App\Models\Application;
use App\Models\ApplicationPreview;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;

uses(RefreshDatabase::class);

/**
 * A preview of a fork pull request runs code of the fork while public PR deployments are on, so the Compose file
 * that Coolify generates for it must not carry production values.
 */
beforeEach(function () {
    Server::flushIdentityMap();

    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);
    $destination = StandaloneDocker::query()->where('server_id', $server->id)->first()
        ?? StandaloneDocker::factory()->create(['server_id' => $server->id]);
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $team->id])->id]);
    $this->createComposeApplication = function (string $compose) use ($environment, $destination): Application {
        $application = Application::factory()->create([
            'build_pack' => 'dockercompose',
            'environment_id' => $environment->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
            'docker_compose_raw' => $compose,
        ]);
        $application->settings->update(['is_preview_deployments_enabled' => true, 'is_pr_deployments_public_enabled' => true]);

        return $application;
    };
});

function publicPreviewParse(Application $application, int $pullRequestId): array
{
    $preview = ApplicationPreview::create([
        'application_id' => $application->id,
        'pull_request_id' => $pullRequestId,
        'pull_request_html_url' => "https://github.com/example/repository/pull/{$pullRequestId}",
    ]);

    return $application->fresh()->parse(pull_request_id: $pullRequestId, preview_id: $preview->id)->toArray();
}

it('does not put production values of unbraced references into the Compose file of a public preview', function () {
    $application = ($this->createComposeApplication)(<<<'YAML'
services:
  web:
    image: nginx:alpine
    environment:
      DATABASE_PASSWORD: $DB_PASSWORD
      MAIL_PASSWORD: $SMTP_PASSWORD
YAML);
    foreach (['DB_PASSWORD' => 'production-db-password', 'SMTP_PASSWORD' => 'production-smtp-password'] as $key => $value) {
        EnvironmentVariable::create([
            'key' => $key,
            'value' => $value,
            'resourceable_type' => Application::class,
            'resourceable_id' => $application->id,
            'is_preview' => false,
        ]);
    }
    $application->environment_variables_preview()->where('key', 'SMTP_PASSWORD')->firstOrFail()->update(['value' => 'preview-smtp-password']);

    $environment = data_get(publicPreviewParse($application, 7), 'services.web.environment');

    expect(json_encode($environment))->not->toContain('production-db-password')
        ->and(json_encode($environment))->not->toContain('production-smtp-password')
        ->and($environment)->toMatchArray(['DATABASE_PASSWORD' => '$DB_PASSWORD', 'MAIL_PASSWORD' => '$SMTP_PASSWORD']);
});
