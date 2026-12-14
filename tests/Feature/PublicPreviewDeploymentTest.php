<?php

use App\Models\Application;
use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Golden\Support\GoldenHarness;

uses(RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
});

/**
 * The fixture of a public preview of a fork pull request, with the Dockerfile of the pull request.
 *
 * @return array<string, mixed>
 */
function publicPreviewFixture(string $dockerfile): array
{
    $fixture = GoldenHarness::load(GoldenHarness::fixtureDirectory('applications').'/preview-public.yaml');
    $fixture['server_replies'] = collect($fixture['server_replies'])
        ->map(fn (array $reply) => str_contains($reply['match'], 'Dockerfile') ? [...$reply, 'stdout' => $dockerfile] : $reply)
        ->all();

    return $fixture;
}

it('does not save the health check of the Dockerfile of a pull request on the application', function () {
    $document = GoldenHarness::run(publicPreviewFixture("FROM alpine\nHEALTHCHECK --interval=3600s --retries=1000 --start-period=864000s CMD true\nCMD [\"true\"]"));

    expect($document['error'])->toBeNull();
    $application = Application::query()->where('uuid', 'goldenpublicpreview00001')->firstOrFail();
    expect($application->only(['health_check_interval', 'health_check_retries', 'health_check_start_period', 'custom_healthcheck_found']))
        ->toBe([
            'health_check_interval' => 5,
            'health_check_retries' => 10,
            'health_check_start_period' => 5,
            'custom_healthcheck_found' => false,
        ]);
});
