<?php

use App\Jobs\CommentConfigPlanJob;
use App\Jobs\PlanEnvironmentConfigJob;
use App\Models\Application;
use App\Models\EnvironmentConfigLink;
use App\Models\EnvironmentConfigRevision;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\PrivateKey;
use App\Models\Server;
use Illuminate\Support\Facades\DB;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/*
 * Reads of coolify.json from a repository. Link 1 follows a branch with a GitHub App on a root server.
 */
$config = fn (array $resources, array $more = []): string => json_encode($more + ['version' => 1, 'resources' => (object) $resources, 'environments' => ['production' => ['branch' => 'main']]], JSON_UNESCAPED_SLASHES);
$answer = fn (?string $config): array => ['match' => 'ls-tree HEAD', 'stdout' => str_repeat('a', 40)."\n".($config === null ? '__COOLIFY_CONFIG_MISSING__' : base64_encode($config))."\n"];
$token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_secret', 'expires_at' => '2030-01-01T00:00:00Z'], 'headers' => ['Date' => 'Wed, 04 Mar 2026 05:06:07 GMT']];
$safe = $config(['cache' => ['type' => 'redis', 'server' => 'store server'], 'web' => ['type' => 'application', 'server' => 'store server', 'build' => ['pack' => 'dockerimage'], 'image' => ['name' => 'nginx', 'tag' => '2']]]);
$set = fn (array $values): Closure => fn () => DB::table('environment_config_links')->where('id', 1)->update($values);
$commit = str_repeat('a', 40);

/** A random ID of the checkout is in the encoded SSH configuration, so the comparison needs the text. */
$readable = function (mixed $value) use (&$readable): mixed {
    if (is_array($value)) {
        return array_map($readable, $value);
    }

    return is_string($value) ? preg_replace_callback("/echo (?:'\\\\'')?'?([A-Za-z0-9+\/=]{40,})/", fn (array $match): string => 'echo '.base64_decode($match[1]), $value) : $value;
};
$normalize = function (array $result) use ($readable): array {
    // PHP puts a sudo script of more than about 8 KB in a second `bash -c`, because the regex of isSingleSudoShellScript()
    // needs more than the JIT stack of PCRE. The script in it is the same.
    array_walk_recursive($result['outside']['ssh'], function (mixed &$value) {
        $start = "sudo bash -c 'sh -c ";
        $value = is_string($value) ? implode("\n", array_map(fn (string $line): string => strlen($line) > 8192 && str_starts_with($line, $start) && str_ends_with($line, "'")
            ? 'sudo '.str_replace("'\\''", "'", substr($line, strlen("sudo bash -c '"), -1)) : $line, explode("\n", $value))) : $value;
    });

    return [...$result, 'outside' => $readable($result['outside'])];
};

$plan = fn (array $args = [], array $case = []): array => $case + [
    'job' => PlanEnvironmentConfigJob::class,
    'args' => $args + ['link' => ['model' => 'EnvironmentConfigLink', 'id' => 1], 'trigger' => 'push', 'commit' => $commit, 'heldApplicationUuids' => ['store-application', 'missing']],
    'outcome' => 'done', 'normalize' => $normalize, 'ssh' => [$answer($safe)], 'http' => [$token],
];
$revision = fn (string ...$text): Closure => fn (array $result) => expect(json_encode($result['rows']['environment_config_revisions'] ?? null, JSON_UNESCAPED_SLASHES))->toContain(...$text);

$comments = 'https://api.github.com/repos/acme/shop/issues/7/comments';
$posted = ['match' => "POST $comments", 'status' => 201, 'body' => ['id' => 5]];
$none = ['match' => "GET $comments", 'body' => [['id' => 1, 'body' => 'Nice'], ['id' => 2, 'body' => null]]];
$old = ['match' => "GET $comments", 'body' => [['id' => 1, 'body' => 'Nice'], ['id' => 44, 'body' => "<!-- coolify-config-plan:store-git -->\nold"]]];
$comment = fn (array $case = []): array => $case + [
    'job' => CommentConfigPlanJob::class,
    'args' => ['link' => ['model' => 'EnvironmentConfigLink', 'id' => 1], 'pullRequestId' => 7, 'headSha' => str_repeat('c', 40)],
    'outcome' => 'done', 'normalize' => $normalize, 'ssh' => [$answer($safe)], 'http' => [$token, $none, $posted],
];
$sent = fn (string ...$text): Closure => fn (array $result) => expect(json_encode($result['outside']['http'], JSON_UNESCAPED_SLASHES))->toContain(...$text);

return [
    // These jobs must change nothing.
    'idle' => [
        'ignores a removed link',
        'does not comment for another source',
    ],
    'seed' => function (): void {
        $f = Fixtures::seed();
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'name' => 'deploy', 'private_key' => $pem]);
        GithubApp::forceCreate(['id' => 7, 'uuid' => 'store-hub', 'name' => 'hub', 'team_id' => $f->team->id, 'is_public' => false, 'private_key_id' => $key->id, 'app_id' => 1234, 'installation_id' => 99, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        GitlabApp::forceCreate(['id' => 7, 'uuid' => 'store-lab', 'name' => 'lab', 'team_id' => $f->team->id, 'is_public' => false, 'private_key_id' => $key->id, 'custom_port' => 2222, 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com']);
        Server::factory()->create(['id' => 50, 'uuid' => 'store-sudo', 'team_id' => $f->team->id, 'name' => 'sudo', 'user' => 'deploy', 'ip' => '10.0.0.50', 'private_key_id' => $f->server->private_key_id]);
        $away = Server::factory()->create(['id' => 51, 'uuid' => 'store-away', 'team_id' => $f->team->id, 'name' => 'away']);
        $away->forceFill(['server_metadata' => ['transfer' => ['status' => 'transferred']]])->save();
        $web = Application::factory()->create($f->location + ['uuid' => 'store-web', 'name' => 'web', 'build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => '1', 'fqdn' => null, 'ports_exposes' => '80']);
        $web->forceFill(['config_key' => 'web'])->saveQuietly();
        $link = EnvironmentConfigLink::forceCreate(['id' => 1, 'uuid' => 'store-git', 'environment_id' => $f->environment->id, 'mode' => 'git', 'repository' => 'acme/shop', 'branch' => 'main', 'file_path' => 'coolify.json', 'webhook_secret' => 'secret',
            'source_type' => GithubApp::class, 'source_id' => 7, 'read_server_id' => $f->server->id, 'destination_type' => $f->destination->getMorphClass(), 'destination_id' => $f->destination->id, 'auto_apply' => true]);
        foreach (['planned', 'waiting_approval', 'applied'] as $status) {
            EnvironmentConfigRevision::forceCreate(['uuid' => "store-$status", 'link_id' => $link->id, 'trigger' => 'push', 'commit_sha' => str_repeat('d', 40), 'status' => $status, 'held_deployments' => [['application_uuid' => 'store-web', 'commit_sha' => null], ['application_uuid' => 'store-application', 'commit_sha' => str_repeat('d', 40)]]]);
        }
    },

    'cases' => [
        'plans a push and applies it' => $plan(case: ['check' => $revision('"planned"', 'superseded', 'image.tag')]),
        'plans the head of the branch' => $plan(['commit' => null, 'trigger' => 'link', 'heldApplicationUuids' => []]),
        'waits for approval' => $plan(case: ['before' => $set(['auto_apply' => false]), 'check' => $revision('waiting_approval')]),
        'waits for approval of a removal' => $plan(case: ['ssh' => [$answer($config([]))], 'check' => $revision('removes_all')]),
        'keeps the plan of a suspended link' => $plan(case: ['before' => $set(['suspended_at' => '2026-03-01 00:00:00'])]),
        'fails without the file' => $plan(case: ['ssh' => [$answer(null)], 'check' => $revision('coolify.json was not found at coolify.json on main.')]),
        'fails for a wrong file' => $plan(case: ['ssh' => [$answer('{"version":2}')], 'check' => $revision('"failed"')]),
        'fails for a plan with errors' => $plan(case: ['ssh' => [$answer($config(['cache' => ['type' => 'redis', 'server' => 'gone']]))], 'check' => $revision('"failed"')]),
        'fails without the credentials in the reason' => $plan(case: [
            'ssh' => [['match' => 'ls-tree HEAD', 'stderr' => "fatal: unable to access 'https://x-access-token:ghs_secret@github.com/acme/shop.git/'", 'exit_code' => 128]],
            'check' => fn (array $result) => expect(json_encode($result['rows']['environment_config_revisions'], JSON_UNESCAPED_SLASHES))->toContain('https://***@github.com')->not->toContain('ghs_secret'),
        ]),
        'fails when the provider gives no token' => $plan(case: ['http' => [['match' => '/access_tokens', 'status' => 404, 'body' => ['message' => 'Not Found'], 'headers' => ['Date' => 'Wed, 04 Mar 2026 05:06:07 GMT']]]]),
        'fails for a server of another instance' => $plan(case: ['before' => $set(['read_server_id' => 51]), 'check' => $revision('was transferred to another Coolify instance.')]),
        'fails without a server' => $plan(case: ['before' => $set(['read_server_id' => null])]),
        'fails for an answer that is not a commit' => $plan(case: ['ssh' => [['match' => 'ls-tree HEAD', 'stdout' => 'hello']]]),
        'reads with sudo and a deploy key' => $plan(case: ['before' => fn () => DB::table('environment_config_links')->update(['read_server_id' => 50, 'source_type' => null, 'source_id' => null, 'private_key_id' => PrivateKey::query()->where('name', 'deploy')->value('id'), 'repository' => 'git@git.example.com:acme/shop.git', 'file_path' => "/deploy/it's.json"])]),
        'reads with the key of a GitLab source' => $plan(case: ['before' => $set(['source_type' => GitlabApp::class, 'repository' => 'git@gitlab.com:acme/shop.git'])]),
        'skips a push that a newer one replaced' => $plan(case: ['before' => $set(['pending_commit_sha' => str_repeat('f', 40)]), 'check' => $revision('skipped')]),
        'skips a replaced push without held deployments' => $plan(['heldApplicationUuids' => []], ['before' => $set(['pending_commit_sha' => str_repeat('f', 40)])]),
        'plans the newest push' => $plan(case: ['before' => $set(['pending_commit_sha' => $commit])]),
        'ignores a removed link' => $plan(['link' => ['model' => 'EnvironmentConfigLink', 'id' => 99]], ['runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside'])->toEqual(['ssh' => [], 'http' => []])->and($result['rows'])->toBe([])]),

        'comments a plan' => $comment(['check' => $sent('### coolify.json plan for', 'Commit `ccccccc`', '`image.tag`')]),
        'updates the comment' => $comment(['http' => [$token, $old, ['match' => 'PATCH https://api.github.com/repos/acme/shop/issues/comments/44', 'body' => ['id' => 44]]], 'check' => $sent('PATCH')]),
        'comments a removal' => $comment(['ssh' => [$answer($config(['web' => ['type' => 'redis', 'server' => 'store server']]))], 'check' => $sent('Destructive changes')]),
        'comments errors of the plan' => $comment(['ssh' => [$answer($config(['a' => ['type' => 'redis', 'server' => 'gone'], 'b' => ['type' => 'redis', 'server' => 'store server', 'no|pe' => 1]]))]]),
        'comments a wrong file' => $comment(['ssh' => [$answer(json_encode(['version' => 1, 'resources' => ['a`|b*' => ['type' => 'x_y'], str_repeat('long', 80) => 5]]))]]),
        'comments a missing file' => $comment(['ssh' => [$answer(null)], 'check' => $sent('was not found at')]),
        'comments a failed read' => $comment(['ssh' => [['match' => 'ls-tree HEAD', 'exit_code' => 1, 'stderr' => 'no']], 'check' => $sent('could not read coolify.json')]),
        'does not comment for another source' => $comment(['before' => $set(['source_type' => GitlabApp::class])]),
        'fails when GitHub refuses the comment' => $comment(['http' => [$token, $none, ['match' => "POST $comments", 'status' => 403, 'body' => ['message' => 'Resource not accessible']]], 'outcome' => 'failed']),
        'fails without the link' => $comment(['args' => ['link' => ['model' => 'EnvironmentConfigLink', 'id' => 99], 'pullRequestId' => 7, 'headSha' => 'c'], 'outcome' => 'failed', 'runtimes' => ['go'], 'check' => fn (array $result) => expect($result['outside'])->toEqual(['ssh' => [], 'http' => []])]),
    ],
];
