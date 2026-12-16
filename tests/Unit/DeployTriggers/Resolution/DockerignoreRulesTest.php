<?php

use App\Services\DeployTriggers\Resolution\DockerignoreRules;
use App\Services\DeployTriggers\Resolution\Glob;

it('turns ignore patterns into exclude rules under the context', function () {
    $rules = DockerignoreRules::parse("# comment\nnode_modules\n/dist\n*.md\n**/*.test.ts\n\n.git", 'apps/web');

    expect($rules)->toBe([
        ['action' => 'exclude', 'kind' => 'dir', 'path' => 'apps/web/node_modules'],
        ['action' => 'exclude', 'kind' => 'dir', 'path' => 'apps/web/dist'],
        ['action' => 'exclude', 'kind' => 'glob', 'pattern' => 'apps/web/*.md'],
        ['action' => 'exclude', 'kind' => 'glob', 'pattern' => 'apps/web/*.md/**'],
        ['action' => 'exclude', 'kind' => 'glob', 'pattern' => 'apps/web/**/*.test.ts'],
        ['action' => 'exclude', 'kind' => 'glob', 'pattern' => 'apps/web/**/*.test.ts/**'],
        ['action' => 'exclude', 'kind' => 'dir', 'path' => 'apps/web/.git'],
    ]);
});

it('uses the repository root for a root context', function () {
    expect(DockerignoreRules::parse('tmp', ''))->toBe([['action' => 'exclude', 'kind' => 'dir', 'path' => 'tmp']]);
});

it('ignores the whole file when it has exceptions or classes', function (string $content) {
    expect(DockerignoreRules::parse($content, ''))->toBe([]);
})->with(["*\n!src", 'file[0-9].txt', '../outside']);

it('excludes only the descendants for a pattern that ends in a double star', function (string $path, bool $excluded) {
    $rules = DockerignoreRules::parse('foo/**', 'apps/web');
    $matched = collect($rules)->contains(fn (array $rule): bool => Glob::matches($rule['pattern'], $path));

    expect($matched)->toBe($excluded);
})->with([
    'the bare path' => ['apps/web/foo', false],
    'a child' => ['apps/web/foo/child', true],
    'a deeper file' => ['apps/web/foo/a/b.txt', true],
    'a sibling' => ['apps/web/foobar', false],
]);

it('splits patterns only on line feeds, as Docker does', function (string $content, bool $excluded) {
    $matched = collect(DockerignoreRules::parse($content, ''))->contains(fn (array $rule): bool => $rule['kind'] === 'dir'
        ? ($rule['path'] === 'src' || str_starts_with('src/index.js', $rule['path'].'/'))
        : Glob::matches($rule['pattern'], 'src/index.js'));

    expect($matched)->toBe($excluded);
})->with([
    'a vertical tab inside one pattern' => ["docs\vsrc", false],
    'two patterns on LF lines' => ["docs\nsrc", true],
    'two patterns on CRLF lines' => ["docs\r\nsrc\r\n", true],
]);
