<?php

/**
 * Golden test: what Coolify sends to a server when a user starts a standalone database.
 *
 * Each fixture in tests/Fixtures/golden/databases/ (and each of its variants) runs the real start through
 * the recording transports. The ordered calls, the written files and the HTTP requests are compared with
 * tests/Fixtures/golden/databases/expected/<case>.yaml. Format: the docblock of GoldenHarness.
 *
 * Accept an intended change: UPDATE_GOLDEN_SNAPSHOTS=1 php artisan test --compact tests/Golden, then review
 * the diff of tests/Fixtures/golden/. Before/after check of a code change: scripts/golden-snapshot-diff.
 */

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

    GoldenHarness::assertMatchesExpected(GoldenHarness::run($fixture), 'databases', $case, $fixture['compare'] ?? 'exact');
})->with(fn () => GoldenHarness::cases('databases'));
