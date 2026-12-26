<?php

use App\Support\InstancePostgres;
use Carbon\CarbonImmutable;

afterEach(fn () => CarbonImmutable::setTestNow());

it('offers the upgrade for the bundled database below the target version', function (string $version, string $host, bool $canUpgrade) {
    expect((new InstancePostgres($version, $host))->canUpgrade())->toBe($canUpgrade);
})->with([
    'bundled 15' => ['15.20', 'coolify-db', true],
    'bundled 18' => ['18.7', 'coolify-db', true],
    'bundled 19' => ['19.0', 'coolify-db', false],
    'newer than the target' => ['20.1', 'coolify-db', false],
    'external 15' => ['15.20', 'db.example.com', false],
]);

it('warns six months before the support of the version ends', function (string $version, string $today, bool $isEnding) {
    CarbonImmutable::setTestNow($today);

    expect((new InstancePostgres($version))->isSupportEnding())->toBe($isEnding);
})->with([
    '15 more than six months before' => ['15.20', '2027-05-10', false],
    '15 less than six months before' => ['15.20', '2027-05-12', true],
    '15 after the end' => ['15.20', '2028-01-01', true],
    'version without a known date' => ['19.0', '2040-01-01', false],
]);

it('needs an upgrade only when support ends and the script can upgrade the database', function (string $version, string $host, string $today, bool $needsUpgrade) {
    CarbonImmutable::setTestNow($today);

    expect((new InstancePostgres($version, $host))->needsUpgrade())->toBe($needsUpgrade);
})->with([
    'support ends soon' => ['15.20', 'coolify-db', '2027-06-01', true],
    'support does not end soon' => ['15.20', 'coolify-db', '2026-12-26', false],
    'external database' => ['15.20', 'db.example.com', '2027-06-01', false],
    'already on the target version' => ['19.0', 'coolify-db', '2027-06-01', false],
]);
