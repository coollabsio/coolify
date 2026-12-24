<?php

use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Webhooks;

$branch = fn (string $name, array $changes = [], string $message = 'Change'): array => ['new' => $changes + ['type' => 'branch', 'name' => $name, 'target' => ['hash' => Webhooks::COMMIT]], 'commits' => [['message' => $message]]];
$cloudPush = fn (array $changes): array => ['repository' => ['full_name' => 'acme/shop', 'uuid' => '{repo}'], 'push' => ['changes' => $changes]];
$cloudPull = fn (array $attributes = []): array => ['repository' => ['full_name' => 'acme/shop', 'uuid' => '{repo}'], 'pullrequest' => $attributes + [
    'id' => 31, 'title' => 'Add a page', 'links' => ['html' => ['href' => 'https://bitbucket.org/acme/shop/pull-requests/31']],
    'source' => ['commit' => ['hash' => '0123456789ab'], 'repository' => ['uuid' => '{repo}']], 'destination' => ['branch' => ['name' => 'main'], 'repository' => ['uuid' => '{repo}']],
]];
$repository = ['id' => 9, 'slug' => 'shop', 'project' => ['key' => 'ACME'], 'links' => ['clone' => [['href' => 'ssh://git@bitbucket.example.com:7999/acme/shop.git'], ['href' => 'https://bitbucket.example.com/scm/acme/shop.git'], ['href' => 5]]]];
$centerPush = fn (array $changes, string $message = 'Change'): array => ['repository' => $repository, 'changes' => $changes, 'commits' => [['message' => $message]]];
$centerChange = fn (string $name, string $type = 'UPDATE', string $ref = 'BRANCH'): array => ['ref' => ['displayId' => $name, 'type' => $ref], 'type' => $type, 'toHash' => Webhooks::COMMIT];
$centerPull = fn (array $attributes = []): array => ['pullRequest' => $attributes + [
    'id' => 41, 'title' => 'Add a page', 'links' => ['self' => [['href' => 'https://bitbucket.example.com/projects/ACME/repos/shop/pull-requests/41']]],
    'fromRef' => ['latestCommit' => Webhooks::COMMIT, 'repository' => $repository], 'toRef' => ['displayId' => 'main', 'repository' => $repository],
]];

return [
    'fixtures' => function (object $f): void {
        Webhooks::connect($f, 'deploy');
        Webhooks::applications($f);
        Webhooks::application($f, 'hook-number', ['git_branch' => '123', 'git_repository' => 'git@bitbucket.org:Acme/Shop.git', 'git_commit_sha' => 'abcdef1']);
        Webhooks::configLink($f);
    },
    'run' => function (object $f, Calls $call) use ($branch, $cloudPush, $cloudPull, $centerPush, $centerChange, $centerPull): void {
        $path = '/webhooks/source/bitbucket/events/manual';
        $send = function (?string $event, array|string $body, ?string $signature = null, bool $reset = true) use ($call, $path): void {
            $body = is_array($body) ? json_encode($body) : $body;
            if ($reset) {
                Webhooks::reset();
            }
            $call('POST', $path, $body, 200, 'anonymous', ($event === null ? [] : ['X-Event-Key' => $event]) + ['X-Hub-Signature' => $signature ?? 'sha256='.Webhooks::sign($body)]);
        };

        // Events and signatures
        foreach ([null, '', ' ', 'repo:fork', 'pr:comment:added', 'issue:created'] as $event) {
            $send($event, $cloudPush([$branch('main')]));
        }
        $send(null, ['eventKey' => 'REPO:refs_changed'] + $centerPush([$centerChange('main')]));
        $send('repo:push', ['eventKey' => 'x'] + $cloudPush([$branch('main')]));
        foreach (['', 'sha1=abc', 'sha256', 'sha256=', 'sha256=0000', 'sha256=a=b'] as $signature) {
            $send('repo:push', $cloudPush([$branch('main')]), $signature);
        }
        foreach (['', '{', '[]', 'payload='.urlencode(json_encode($cloudPush([$branch('main')])))] as $raw) {
            $send('repo:push', $raw);
        }

        // Cloud
        foreach ([
            [$branch('main')], [$branch('main'), $branch('develop', [], 'x [skip ci]'), $branch('main')], [$branch('123', ['target' => []])], [$branch('main', ['type' => 'tag'])], [['new' => null]], [], [$branch('missing')],
            [$branch('main', ['target' => ['hash' => 'x']])], [$branch('main', [], '[skip cd]')], ['x' => $branch('main')],
        ] as $changes) {
            $send('Repo:Push', $cloudPush($changes));
        }
        $send('repo:push', $cloudPush([$branch('main')]));
        $send('repo:push', $cloudPush([$branch('main')]), reset: false);
        $send('repo:push', ['repository' => ['full_name' => 'acme']] + $cloudPush([$branch('main')]));
        foreach (['pullrequest:created', 'pullrequest:updated'] as $event) {
            $send($event, $cloudPull());
        }
        $side = fn (string $uuid, ?string $hash = '0123456789ab'): array => ['source' => ['commit' => ['hash' => $hash], 'repository' => ['uuid' => $uuid]]];
        foreach ([$side('{fork}'), $side('{repo}', null) + ['id' => 32], ['title' => '[skip ci]'], ['title' => []], ['id' => 0], ['links' => ['html' => ['href' => 'x']]], ['links' => null, 'id' => 33], ['destination' => null], ['destination' => ['branch' => ['name' => 'missing']]]] as $attributes) {
            $send('pullrequest:created', $cloudPull($attributes));
        }
        $send('pullrequest:created', ['pullrequest' => 'x', 'repository' => ['full_name' => 'acme/shop']]);
        $send('pullrequest:rejected', $cloudPull(['destination' => ['branch' => ['name' => 'renamed']]]), reset: false);
        $send('pullrequest:fulfilled', $cloudPull(['id' => 999]), reset: false);

        // Data Center
        foreach ([[$centerChange('main'), $centerChange('develop', 'ADD')], [$centerChange('main', 'DELETE')], [$centerChange('main', 'UPDATE', 'TAG')], []] as $changes) {
            $send('repo:refs_changed', $centerPush($changes));
        }
        $send('repo:refs_changed', $centerPush([$centerChange('main')], 'Work [skip ci]'));
        $send('repo:refs_changed', ['repository' => ['links' => ['clone' => [['href' => 'https://bitbucket.example.com/scm/acme/shop.git']]]]] + $centerPush([$centerChange('main')]));
        $send('repo:refs_changed', ['repository' => ['slug' => 'shop']] + $centerPush([$centerChange('main')]));
        foreach (['pr:opened', 'pr:from_ref_updated', 'pr:modified'] as $event) {
            $send($event, $centerPull());
        }
        $send('pr:opened', $centerPull(['fromRef' => ['repository' => ['id' => 10]]]));
        $send('pr:opened', $centerPull(['toRef' => ['displayId' => '']]));
        foreach (['pr:declined', 'pr:merged', 'pr:deleted'] as $event) {
            $send($event, $centerPull(), reset: false);
        }
    },
];
