<?php

use App\Actions\Application\LoadComposeFile;
use App\Models\Application;
use App\Models\Environment;
use App\Models\GiteaApp;
use App\Models\GithubApp;
use App\Models\GitlabApp;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;

/*
 * The load of a Compose file from a Git repository. Application 1 runs on a root server, application 2 on a server with
 * a sudo user. The results also have the message of the failure, because the user sees it.
 */
$compose = <<<'YAML'
    services:
      web:
        image: 'nginx:1.27'
        environment:
          - SERVICE_FQDN_WEB_80
          - 'MODE=${MODE:-production}'
        volumes:
          - 'data:/data'
          - './nginx.conf:/etc/nginx/nginx.conf'
      db:
        image: 'postgres:16'
        environment:
          - 'POSTGRES_PASSWORD=${SERVICE_PASSWORD_DB}'
    YAML;
$with = fn (string $sections): string => "services:\n  web:\n    image: 'nginx:1.27'\n".$sections;
$answers = fn (string $source): array => ['match' => 'cat-file blob', 'stdout' => $source];
$fails = fn (string $match, string $error, int $code = 1): array => ['match' => $match, 'stderr' => $error, 'exit_code' => $code];
$token = ['match' => '/access_tokens', 'status' => 201, 'body' => ['token' => 'ghs_secret+token', 'expires_at' => '2030-01-01T00:00:00Z']];
$set = fn (array $values, array $settings = [], int $id = 1): Closure => function () use ($values, $settings, $id) {
    DB::table('applications')->where('id', $id)->update($values);
    $settings === [] || DB::table('application_settings')->where('application_id', $id)->update($settings);
};

/** The scripts that the server ran, without the output that PHP and Go log. */
$scripts = fn (array $result): string => json_encode($result['outside']['ssh'], JSON_UNESCAPED_SLASHES);

/** A random ID of the checkout is in the encoded SSH configuration, so the comparison needs the text. */
$readable = function (mixed $value) use (&$readable): mixed {
    if (is_array($value)) {
        return array_map($readable, $value);
    }

    return is_string($value) ? preg_replace_callback("/echo '([A-Za-z0-9+\/=]{40,})'|echo '\\\\''([A-Za-z0-9+\/=]{40,})'\\\\''/", fn (array $match): string => 'echo '.base64_decode($match[2] ?? $match[1]), $value) : $value;
};
$normalize = function (array $result) use ($readable): array {
    // PHP and Go make their own random passwords.
    array_walk_recursive($result['rows'], function (mixed &$value) {
        $value = is_string($value) ? preg_replace('/^s:32:"[A-Za-z0-9]{32}";$/', '<password>', $value) : $value;
    });
    // PHP puts a sudo script of more than about 8 KB in a second `bash -c`, because the regex of isSingleSudoShellScript()
    // needs more than the JIT stack of PCRE. The script in it is the same.
    array_walk_recursive($result['outside']['ssh'], function (mixed &$value) {
        $start = "sudo bash -c 'sh -c ";
        $value = is_string($value) ? implode("\n", array_map(fn (string $line): string => strlen($line) > 8192 && str_starts_with($line, $start) && str_ends_with($line, "'")
            ? 'sudo '.str_replace("'\\''", "'", substr($line, strlen("sudo bash -c '"), -1)) : $line, explode("\n", $value))) : $value;
    });
    $exception = (string) DB::table('failed_jobs')->value('exception');
    // PHP adds the class, the place and the stack trace. The last exception of a chain is the one of the job.
    if (preg_match('/^[\w\\\\]*?(?:Exception|Error): (.*?) in \/\S+:\d+\nStack trace:/s', last(explode("\n\nNext ", $exception)), $match) === 1) {
        $exception = $match[1];
    }

    return [...$result, 'outside' => $readable($result['outside']), 'error' => $exception];
};

$github = $set(['git_repository' => 'acme/shop', 'source_id' => 7, 'source_type' => GithubApp::class]);
$date = ['Date' => 'Wed, 04 Mar 2026 05:06:07 GMT'];

/** One load of application 1, or of another one. */
$load = fn (array $case = []): array => $case + [
    'job' => LoadComposeFile::class,
    'args' => ['application' => ['model' => 'Application', 'id' => $case['application'] ?? 1]],
    'outcome' => 'done',
    'normalize' => $normalize,
    'ssh' => [$answers($compose)],
];
/** A load that fails and does not change the application. */
$refused = fn (string $text, array $case): array => $load($case + [
    'outcome' => 'failed',
    'check' => fn (array $result) => expect($result['error'])->toContain($text)->and($result['rows'])->not->toHaveKey('applications'),
]);
$includes = fn (string $files): array => [
    ['match' => 'docker compose version', 'stdout' => 'v2.29.7'],
    ['match' => 'git show', 'stdout' => $files],
    $answers($files),
];

return [
    'seed' => function () {
        InstanceSettings::forceCreate(['id' => 0]);
        Team::factory()->create(['id' => 0]);
        Team::factory()->create(['id' => 3]);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $pem);
        $key = PrivateKey::factory()->create(['id' => 1, 'team_id' => 0]);
        PrivateKey::factory()->create(['id' => 2, 'team_id' => 0, 'private_key' => $pem]);
        openssl_pkey_export(openssl_pkey_new(['private_key_bits' => 2048]), $other);
        PrivateKey::factory()->create(['id' => 3, 'team_id' => 3, 'private_key' => $other]);
        $project = Project::factory()->create(['team_id' => 0, 'name' => 'Shop']);
        $environment = Environment::where('project_id', $project->id)->firstOrFail();
        foreach ([1 => 'root', 2 => 'deploy'] as $id => $user) {
            Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'team_id' => 0, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
            Application::factory()->create([
                'id' => $id, 'uuid' => "stack-$id", 'name' => "Shop $id", 'build_pack' => 'dockercompose', 'compose_parsing_version' => '5', 'environment_id' => $environment->id,
                'git_repository' => 'https://git.example.com/acme/shop.git', 'git_branch' => 'main', 'git_commit_sha' => 'HEAD', 'base_directory' => '/', 'docker_compose_location' => '/docker-compose.yaml',
                'destination_type' => StandaloneDocker::class, 'destination_id' => StandaloneDocker::where('server_id', $id)->value('id'), 'fqdn' => null,
            ]);
        }
        DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'wildcard_domain' => 'http://apps.example.com']);
        DB::table('application_settings')->update(['is_git_shallow_clone_enabled' => false, 'is_git_submodules_enabled' => false]);
        $source = ['id' => 7, 'uuid' => 'source', 'name' => 'source', 'team_id' => 0, 'is_public' => false];
        GithubApp::forceCreate([...$source, 'private_key_id' => 2, 'app_id' => 1234, 'installation_id' => 99, 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com']);
        GithubApp::forceCreate([...$source, 'id' => 8, 'uuid' => 'public', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => true]);
        $oauth = ['access_token' => 'access/token', 'refresh_token' => 'refresh', 'client_id' => 'client', 'client_secret' => 'secret', 'expires_at' => now()->addYear()->getTimestamp()];
        GitlabApp::forceCreate([...$source, ...$oauth, 'api_url' => 'https://gitlab.example.com:8443/git/api/v4', 'html_url' => 'https://gitlab.example.com:8443/git/', 'custom_user' => 'gitlab']);
        GitlabApp::forceCreate([...$source, 'id' => 8, 'uuid' => 'key', 'api_url' => 'https://gitlab.com/api/v4', 'html_url' => 'https://gitlab.com', 'custom_port' => 2222, 'private_key_id' => 2]);
        GiteaApp::forceCreate([...$source, ...$oauth, 'api_url' => 'https://gitea.example.com/api/v1', 'html_url' => 'https://gitea.example.com']);
    },

    'cases' => [
        'loads the file of a public repository' => $load([
            'check' => fn (array $result) => expect($result['rows']['applications']['changed'][1]['docker_compose_raw'][1])->toBe($compose)
                ->and($result['rows'])->toHaveKeys(['environment_variables', 'local_persistent_volumes', 'local_file_volumes'])
                ->and($scripts($result))->toContain('--filter=blob:none', 'refs/heads/main', 'rm -rf /tmp/'),
        ]),
        'loads the file with sudo from a folder of the repository' => $load([
            'application' => 2,
            'before' => $set(['base_directory' => '/deploy dir/', 'docker_compose_location' => '/stack/compose.yml', 'git_branch' => "feat/it's"], [], 2),
            'check' => fn (array $result) => expect($scripts($result))->toContain('sudo mkdir -m 700', 'deploy dir/stack/compose.yml'),
        ]),
        'loads the file of a submodule at a commit' => $load(['before' => $set(['git_commit_sha' => str_repeat('a', 40)], ['is_git_submodules_enabled' => true])]),
        'loads the file of a submodule from a shallow clone at a commit' => $load(['before' => $set(['git_commit_sha' => str_repeat('a', 40)], ['is_git_submodules_enabled' => true, 'is_git_shallow_clone_enabled' => true])]),
        'loads the file from a shallow clone at a short commit' => $load(['before' => $set(['git_commit_sha' => 'abcdef1'], ['is_git_shallow_clone_enabled' => true])]),
        'keeps the domains of services that are still in the file' => $load([
            'before' => $set(['docker_compose_domains' => json_encode(['web' => ['domain' => 'https://shop.example.com'], 'old_api' => ['domain' => 'https://api.example.com']])]),
            'check' => fn (array $result) => expect(json_encode($result['rows']['applications'], JSON_UNESCAPED_SLASHES))->toContain('shop.example.com')
                ->and(json_encode($result['rows']['applications']['changed'][1]['docker_compose_domains'][1]))->not->toContain('api.example.com'),
        ]),
        'drops the domains of services that are gone' => $load(['before' => $set(['docker_compose_domains' => json_encode(['api.v1' => ['domain' => 'https://api.example.com']])])]),
        // With a new bind mount, PHP stops in the parser: LocalFileVolume::ownerResource() does not find a resource in the trash.
        'loads the file for an application in the trash' => $load(['before' => $set(['deleted_at' => '2026-03-02 00:00:00']), 'ssh' => [$answers($with("    volumes:\n      - 'data:/data'\n"))]]),

        'uses the username and the password of the repository' => $load(['before' => fn () => Application::find(1)->forceFill([
            'git_repository' => 'https://git.example.com:8443/acme/shop.git', 'git_https_username' => 'bot', 'git_https_password' => 'pa$$word', 'git_commit_sha' => str_repeat('b', 40),
        ])->saveQuietly()]),
        'uses the SSH address of a repository without a key' => $load(['before' => function () use ($set) {
            $set(['git_repository' => 'git@git.example.com:2222/acme/shop.git', 'git_ssh_known_hosts' => "[git.example.com]:2222  ssh-ed25519 AAAAC3Nz\r\ngithub.com ssh-ed25519 AAAAOther\nnot a key\n[git.example.com]:2222 ssh-ed25519 AAAAC3Nz\n"])();
            Cache::forever('git-provider-host-keys:bitbucket.org,[altssh.bitbucket.org]:443', ['bitbucket.org,[altssh.bitbucket.org]:443 ssh-ed25519 AAAANewKey']);
        }]),
        'uses a deploy key' => $load(['application' => 2, 'before' => $set(['git_repository' => 'git@github.com:acme/shop.git', 'private_key_id' => 2, 'git_commit_sha' => 'abcdef1'], ['is_git_shallow_clone_enabled' => true, 'is_git_submodules_enabled' => true], 2)]),
        'uses a deploy key with an SSH URL' => $load(['before' => $set(['git_repository' => 'ssh://git@git.example.com:2222/acme/shop.git', 'private_key_id' => 2, 'git_commit_sha' => str_repeat('c', 40)])]),
        'uses a deploy key with the host of a source' => $load(['before' => $set(['git_repository' => 'acme/shop', 'private_key_id' => 2, 'source_id' => 8, 'source_type' => GitlabApp::class])]),
        'uses the token of a GitHub App' => $load(['http' => [$token], 'before' => $set(['git_repository' => 'acme/shop', 'source_id' => 7, 'source_type' => GithubApp::class, 'git_commit_sha' => str_repeat('d', 40)])]),
        'uses the public GitHub source' => $load(['before' => $set(['git_repository' => 'acme/shop', 'source_id' => 8, 'source_type' => GithubApp::class])]),
        'uses the token of a GitLab source' => $load(['before' => $set(['git_repository' => 'acme/shop', 'source_id' => 7, 'source_type' => GitlabApp::class], ['is_git_submodules_enabled' => true])]),
        'uses the key of a GitLab source' => $load(['before' => $set(['git_repository' => 'git@gitlab.com:acme/shop.git', 'source_id' => 8, 'source_type' => GitlabApp::class])]),
        'does not use the key of another team' => $load(['before' => function () use ($set) {
            $set(['git_repository' => 'git@gitlab.com:acme/shop.git', 'source_id' => 8, 'source_type' => GitlabApp::class])();
            DB::table('gitlab_apps')->where('id', 8)->update(['private_key_id' => 3]);
        }]),
        'uses the token of a Gitea source' => $load(['before' => $set(['git_repository' => 'acme/shop', 'source_id' => 7, 'source_type' => GiteaApp::class, 'git_commit_sha' => str_repeat('e', 40)])]),

        'merges the included and extended files' => $load([
            'before' => $set(['base_directory' => '/app']),
            'ssh' => [
                ['match' => 'docker compose version', 'stdout' => 'v2.29.7'],
                ['match' => 'config --no-interpolate', 'stdout' => "name: app\nservices:\n  web:\n    image: nginx\n    volumes:\n      - type: bind\n        source: conf/nginx.conf\n        target: /etc/nginx.conf\n      - type: volume\n        source: data\n        target: /data\nvolumes:\n  data: {}\n"],
                ['match' => 'app/api/compose.yaml', 'stdout' => "include:\n  - ../db.yaml\nservices:\n  api:\n    image: !reset null\n    extends:\n      file: common.yaml\n      service: base\n"],
                ['match' => 'app/api/common.yaml', 'stdout' => "services:\n  base:\n    image: busybox\n"],
                ['match' => 'app/db.yaml', 'stdout' => "services:\n  db:\n    image: postgres:16\n"],
                ['match' => 'git show', 'stdout' => "include:\n  - path: api/compose.yaml\n    env_file: api/.env\n  - path: [db.yaml]\n    project_directory: .\n    env_file: [a.env, a.env]\n".$with('')],
                $answers("include:\n  - path: api/compose.yaml\n    env_file: api/.env\n  - path: [db.yaml]\n    project_directory: .\n    env_file: [a.env, a.env]\n".$with('')),
            ],
            'check' => fn (array $result) => expect($result['rows']['applications']['changed'][1]['docker_compose_raw'][1])->toContain('./conf/nginx.conf')
                ->and($scripts($result))->toContain('app/api/.env', 'app/a.env'),
        ]),
        'refuses an include outside of the repository' => $refused('must stay inside the repository', ['ssh' => $includes("include:\n  - ../db.yaml\n".$with(''))]),
        'refuses a remote include' => $refused('Remote includes are not supported', ['ssh' => $includes("include:\n  - https://example.com/db.yaml\n".$with(''))]),
        'refuses an include with a variable' => $refused('cannot use variables', ['ssh' => $includes("include:\n  - path: db.yaml\n    env_file: '\${FILE}'\n".$with(''))]),
        'refuses an include that is not a list' => $refused('must be a list', ['ssh' => $includes("include: db.yaml\n".$with(''))]),
        'refuses an include without a path' => $refused('needs a path', ['ssh' => $includes("include:\n  - env_file: a.env\n".$with(''))]),
        'refuses an include that is not a Compose file' => $refused('db.yaml is not a Docker Compose file', ['ssh' => [['match' => 'flat/db.yaml', 'stdout' => 'text'], ['match' => 'flat/docker-compose.yaml', 'stdout' => "include:\n  - db.yaml\n"], ...$includes("include:\n  - db.yaml\n".$with(''))]]),
        'refuses an include with an old Docker Compose' => $refused('The server has Docker Compose 2.24.9', ['ssh' => [['match' => 'docker compose version', 'stdout' => '2.24.9'], $answers("include:\n  - db.yaml\n")]]),
        'refuses an include that Docker Compose cannot merge' => $refused('service &quot;api&quot; is not defined', ['ssh' => [['match' => 'docker compose version', 'stdout' => '2.29.7'], $fails('config --no-interpolate', 'service "api" is not defined', 15), ['match' => 'flat/', 'stdout' => $with('')], $answers("include: []\n".$with(''))]]),

        'tells the reason when the repository is not accessible' => $refused('https://***@git.example.com', ['ssh' => [$fails('ls-remote', "Cloning into 'x'...\nremote: <b>denied</b>\nfatal: unable to access 'https://bot:secret@git.example.com/': 403", 128)]]),
        'tells that a host key is not the saved one' => $refused('is not the saved or published key', ['ssh' => [$fails('ls-remote', 'Host key verification failed.', 128)]]),
        'tells that an old SSH client cannot trust a host' => $refused('OpenSSH older than 7.6', ['ssh' => [$fails('ls-remote', 'No ED25519 host key is known for git.example.com and you have requested strict checking.', 128)]]),
        'tells that the connection broke' => $refused('Clone depth', ['ssh' => [$fails('cat-file', "error: RPC failed; curl 56\nfatal: early EOF\n".str_repeat('ü', 400), 128)]]),
        'tells that the source is gone' => $refused('GitHub App with ID 99) does not exist', ['before' => $set(['source_id' => 99, 'source_type' => GithubApp::class])]),
        'tells that the deploy key is gone' => $refused('Private key not found', ['before' => function () use ($set) {
            DB::statement('SET session_replication_role = replica');
            $set(['private_key_id' => 99])();
            DB::statement('SET session_replication_role = DEFAULT');
        }]),
        'tells that GitHub gives no token' => $refused('Bad credentials', ['before' => $github, 'http' => [['match' => '/access_tokens', 'status' => 401, 'headers' => $date, 'body' => ['message' => 'Bad credentials']]]]),
        'tells that the clock differs from GitHub' => $refused('out of sync', ['before' => $github, 'http' => [['match' => '/access_tokens', 'status' => 401, 'headers' => ['Date' => 'Wed, 04 Mar 2026 06:06:07 GMT'], 'body' => ['message' => 'Bad credentials']]]]),
        'tells that GitHub is not reachable' => $refused('cURL error 28', ['before' => $github, 'http' => [['match' => '/access_tokens', 'error' => 'timeout']]]),
        'tells that the file does not exist' => $refused('not found at: /docker-compose.yaml', ['ssh' => [$fails('cat-file', 'No such file')]]),
        'tells that the file is a symbolic link' => $refused('is a symbolic link', ['ssh' => [$fails('cat-file', 'The Docker Compose file is a symbolic link.')]]),
        'tells that the repository does not exist' => $refused('Repository does not exist', ['ssh' => [$fails('cat-file', "fatal: repository 'https://git.example.com/acme/shop.git/' does not exist", 128)]]),
        'tells that the deploy key has no access' => $refused('Your deploy key does not have access', ['before' => $set(['private_key_id' => 2]), 'ssh' => [$fails('cat-file', "fatal: repository 'acme/shop' does not exist", 128)]]),
        'refuses a file that is too large' => $refused('5 MiB size limit', ['ssh' => [$answers('__COOLIFY_COMPOSE_TOO_LARGE__')]]),
        'refuses an empty file' => $refused('is empty', ['ssh' => []]),
        'refuses an unsafe file' => $refused('is not safe to use', ['ssh' => [$answers("services:\n  'web;id':\n    image: nginx\n")]]),
        'refuses a file that is not YAML' => $refused('is not safe to use', ['ssh' => [$answers("services:\n  web: [\n")]]),
        'refuses a new reference to a shared variable' => $refused('Coolify did not load the Docker Compose file', ['ssh' => [$answers($with("    environment:\n      - 'TOKEN={{team.TOKEN}}'\n"))]]),
        'keeps a reference to a shared variable that a user saved' => $load(['before' => $set(['docker_compose_raw' => $with("    environment:\n      - 'TOKEN={{team.TOKEN}}'\n")]), 'ssh' => [$answers($with("    environment:\n      - 'KEY={{ team.TOKEN }}'\n"))]]),
        'gives an application of an old parser to PHP' => $load([
            'runtimes' => ['go'], 'before' => $set(['compose_parsing_version' => '2']),
            'check' => fn (array $result) => expect($result['rows'])->toBe([])->and($result['outside']['ssh'])->toBe([])->and(array_column($result['queued'], 'class'))->toBe([LoadComposeFile::class]),
        ]),
    ],
];
