<?php

use App\Services\DeployTriggers\CompiledTriggerSet;

$conformance = json_decode(file_get_contents(dirname(__DIR__, 2).'/Fixtures/affected/matcher-conformance.json'), true, flags: JSON_THROW_ON_ERROR);

it('passes the matcher conformance case', function (array $compiled, string $file, bool $expected) {
    expect(CompiledTriggerSet::fromArray($compiled)->matches($file))->toBe($expected);
})->with(collect($conformance['cases'])->mapWithKeys(fn (array $case, int $index): array => [
    "#{$index} {$case['note']}" => [$case['compiled'], $case['file'], $case['expected']],
])->all());

it('rejects unknown rule kinds', function () {
    CompiledTriggerSet::fromArray(['version' => 1, 'all_of' => [[
        'limit' => 'workspace', 'default' => 'include',
        'rules' => [['action' => 'include', 'kind' => 'regex', 'pattern' => '.*']],
    ]], 'lockfiles' => []]);
})->throws(InvalidArgumentException::class);

it('rejects an unknown version', function () {
    CompiledTriggerSet::fromArray(['version' => 2, 'all_of' => [], 'lockfiles' => []]);
})->throws(InvalidArgumentException::class);

it('returns the first matching path and knows the lockfiles', function () {
    $set = CompiledTriggerSet::fromArray(['version' => 1, 'all_of' => [[
        'limit' => 'workspace', 'default' => 'exclude',
        'rules' => [['action' => 'include', 'kind' => 'dir', 'path' => 'apps/web']],
    ]], 'lockfiles' => ['pnpm-lock.yaml']]);

    expect($set->firstMatch(['README.md', 'apps/web/a.ts', 'apps/web/b.ts']))->toBe('apps/web/a.ts')
        ->and($set->firstMatch(['README.md']))->toBeNull()
        ->and($set->lockfiles())->toBe(['pnpm-lock.yaml'])
        ->and($set->isLockfile('pnpm-lock.yaml'))->toBeTrue()
        ->and($set->isLockfile('apps/web/pnpm-lock.yaml'))->toBeFalse();
});

it('lets the last matching rule win across 500 dir rules and a glob', function () {
    $rules = [];
    for ($i = 0; $i < 500; $i++) {
        $rules[] = ['action' => $i % 2 === 0 ? 'exclude' : 'include', 'kind' => 'dir', 'path' => "packages/pkg-{$i}"];
    }
    $rules[] = ['action' => 'include', 'kind' => 'glob', 'pattern' => '**/package.json'];
    $set = CompiledTriggerSet::fromArray(['version' => 1, 'all_of' => [['limit' => 'workspace', 'default' => 'include', 'rules' => $rules]], 'lockfiles' => []]);

    for ($package = 0; $package < 600; $package++) {
        // Packages 0-499 have a dir rule (even excludes, odd includes); 500-599 fall back to the default include.
        $expected = $package >= 500 || $package % 2 === 1;
        expect($set->matches("packages/pkg-{$package}/src/deep/file.ts"))->toBe($expected, "packages/pkg-{$package}")
            // The glob comes after every dir rule, so it includes package.json also in excluded packages.
            ->and($set->matches("packages/pkg-{$package}/package.json"))->toBeTrue();
    }
});
