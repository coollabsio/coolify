<?php

use App\Services\ComposeBuildPaths;
use Illuminate\Filesystem\Filesystem;
use Symfony\Component\Process\Process;
use Symfony\Component\Yaml\Yaml;

beforeEach(function () {
    $this->root = sys_get_temp_dir().'/coolify-build-paths-'.bin2hex(random_bytes(4));
    $this->checkout = "{$this->root}/checkout";
    $this->base = "{$this->checkout}/base";
    foreach (["{$this->base}/app", "{$this->checkout}/docker", "{$this->root}/outside"] as $directory) {
        mkdir($directory, 0700, true);
    }
    symlink("{$this->root}/outside", "{$this->base}/link");
    symlink("{$this->root}/missing", "{$this->base}/gone");
    symlink('../docker', "{$this->base}/inner");
});

afterEach(function () {
    (new Filesystem)->deleteDirectory($this->root);
});

test('a build path that leaves the repository through a symbolic link is found', function (string $service, string $expected) {
    $compose = Yaml::parse("services:\n  web:\n    {$service}\n");
    $process = new Process(['sh', '-c', ComposeBuildPaths::outsideScript($this->checkout, $this->base, ComposeBuildPaths::of($compose))]);
    $process->mustRun();

    expect(trim($process->getOutput()))->toBe(str_replace('<base>', $this->base, $expected));
})->with([
    'folder' => ['build: ./app', 'inside'],
    'project directory' => ['build: .', 'inside'],
    'link inside the repository' => ['build: ./inner', 'inside'],
    'Dockerfile in a parent folder' => ['build: {context: ./app, dockerfile: ../../docker/x}', 'inside'],
    'folder that does not exist' => ['build: ./absent', 'inside'],
    'linked context' => ['build: ./link', 'outside ./link'],
    'link without a target' => ['build: {context: ./gone}', 'outside ./gone'],
    'parent of a linked folder' => ['build: {context: link/..}', 'outside link/..'],
    'link behind a folder that does not exist' => ['build: {context: absent/../link}', 'outside <base>/link'],
    'linked Dockerfile' => ['build: {context: ./app, dockerfile: ../link}', 'outside ./app/../link'],
    'linked additional context' => ['build: {context: ./app, additional_contexts: {shared: ./link, base: "docker-image://alpine", other: "service:web"}}', 'outside ./link'],
    'linked additional context in a list' => ['build: {context: ./app, additional_contexts: ["shared=./link"]}', 'outside ./link'],
]);

test('only the local paths of builds are checked', function (string $compose, array $expected) {
    expect(ComposeBuildPaths::of(Yaml::parse($compose)))->toBe($expected);
})->with([
    'no build' => ["services:\n  web: {image: nginx}\nsecrets:\n  key: {file: ./key}\n", []],
    'remote context' => ["services:\n  web: {build: 'https://example.com/a.git'}\n  api: {build: 'git@example.com:a.git'}\n", []],
    'files of secrets' => ["services:\n  web: {build: .}\nsecrets:\n  key: {file: ./key}\n", ['.', './Dockerfile', './key']],
    'inline Dockerfile' => ["services:\n  web: {build: {dockerfile_inline: FROM alpine}}\n", ['.']],
]);
