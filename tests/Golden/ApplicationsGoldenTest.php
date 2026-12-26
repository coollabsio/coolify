<?php

/**
 * Golden test: what Coolify sends to a server when a user deploys an application.
 *
 * Each fixture in tests/Fixtures/golden/applications/ (and each of its variants) runs the real deployment job
 * through the recording transports, with scripted server replies. The ordered calls, the written files (on the
 * server and in the deployment helper container, with the generated docker-compose.yaml and its proxy labels)
 * and the HTTP requests are compared with tests/Fixtures/golden/applications/expected/<case>.yaml.
 * Format: the docblock of GoldenHarness.
 *
 * Accept an intended change: UPDATE_GOLDEN_SNAPSHOTS=1 php artisan test --compact tests/Golden, then review
 * the diff of tests/Fixtures/golden/. Before/after check of a code change: scripts/golden-snapshot-diff.
 */

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Server;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Tests\Golden\Support\GoldenHarness;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

beforeEach(function () {
    Server::flushIdentityMap();
});

it('sends the recorded commands and files to the server', function (string $path, ?string $variant) {
    $fixture = GoldenHarness::load($path, $variant);
    $case = pathinfo($path, PATHINFO_FILENAME).($variant === null ? '' : "-{$variant}");

    GoldenHarness::assertMatchesExpected(GoldenHarness::run($fixture), 'applications', $case, $fixture['compare'] ?? 'exact');
})->with(fn () => GoldenHarness::cases('applications'));

it('shows a healthy application after the new container passes its health check', function () {
    GoldenHarness::run(GoldenHarness::load(GoldenHarness::fixtureDirectory('applications').'/dockerfile.yaml', null));

    expect(Application::sole()->status)->toBe('running:healthy');
});

it('releases the reserved build server when the deployment falls back to the deployment server', function () {
    // The build server becomes unusable after the queue reserved it, and before the job starts.
    ApplicationDeploymentQueue::creating(function (ApplicationDeploymentQueue $deployment): void {
        $buildServer = Server::where('uuid', 'goldenbuildserver0000001')->sole();
        $buildServer->settings->update(['is_usable' => false]);
        $deployment->build_server_id = $buildServer->id;
    });

    GoldenHarness::run(GoldenHarness::load(GoldenHarness::fixtureDirectory('applications').'/build-server.yaml', null));

    $deployment = ApplicationDeploymentQueue::sole();
    expect($deployment->status)->toBe('finished')
        ->and($deployment->logs)->toContain('No suitable build server found. Using the deployment server.')
        ->and($deployment->build_server_id)->toBeNull();
});
