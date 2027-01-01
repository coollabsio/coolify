<?php

use App\Models\GithubApp;
use App\Models\Server;
use App\Services\ProjectConfig\RepositoryFileReader;
use Illuminate\Support\Facades\DB;

const CREATE_JSON = ['Accept' => 'application/json', 'Content-Type' => 'application/json'];
const CREATE_PAGE = '/project/project-shop/environment/env-staging/new';

/** The destination of a server of the lab. */
function networkOf(string $server): string
{
    return (string) DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', $server)->value('id'))->value('uuid');
}

/** Usable servers, build servers, sources and keys. */
function openShop(LaravelGoWebLab $lab): void
{
    DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
    // It runs on two servers, and Go deploys it only with an image name.
    DB::table('applications')->where('uuid', 'app-shop')->update(['docker_registry_image_name' => 'registry.example.com/shop']);
    $template = Server::where('name', 'Node 10')->first();
    foreach (['builder' => ['is_build_server' => true, 'server_role' => 'build'], 'swarm' => ['is_swarm_manager' => true], 'gone' => ['is_usable' => false]] as $name => $settings) {
        $server = Server::factory()->create(['uuid' => "create-$name", 'name' => $name, 'ip' => '10.0.9.'.strlen($name), 'description' => null, 'team_id' => $template->team_id, 'private_key_id' => $template->private_key_id]);
        DB::table('server_settings')->where('server_id', $server->id)->update(['is_reachable' => true, 'is_usable' => true, ...$settings]);
    }
    if (! DB::table('github_apps')->where('id', 0)->exists()) {
        GithubApp::forceCreate(['id' => 0, 'uuid' => 'github-public', 'name' => 'Public GitHub', 'api_url' => 'https://api.github.com', 'html_url' => 'https://github.com', 'is_public' => true, 'team_id' => 0]);
    }
    sourceApp($lab, 'github', sourceRegistered($lab, ['id' => 5, 'name' => 'Bakery App']));
    sourceApp($lab, 'gitlab', sourceConnected('gitlab', ['id' => 6]));
    sourceApp($lab, 'gitea', sourceConnected('gitea', ['id' => 7]));
    sourceApp($lab, 'github', ['id' => 8, 'uuid' => 'github-draft', 'name' => 'Draft']);
    sourceApp($lab, 'github', ['id' => 9, 'uuid' => 'github-garage', 'name' => 'Garage App', 'team_id' => $lab->ids['teams']['garage'], 'app_id' => 1, 'installation_id' => 2]);
    sourceKey($lab, 'garage', 'Garage key');
}

/** Values that a data set cannot know: ids and networks. */
function fillCreate(array $form): array
{
    return array_map(fn (mixed $value): mixed => match (true) {
        ! is_string($value) => $value,
        str_starts_with($value, 'network:') => networkOf(substr($value, 8)),
        str_starts_with($value, 'server:') => DB::table('servers')->where('name', substr($value, 7))->value('id'),
        str_starts_with($value, 'key:') => DB::table('private_keys')->where('name', substr($value, 4))->value('id'),
        default => $value,
    }, $form);
}

function createIn(Closure $request, string $user = 'owner', array $http = [], array $ssh = [], array $grant = []): void
{
    inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($request, $user, $http, $ssh, $grant) {
        openShop($lab);
        if ($grant !== []) {
            grantInBakery($lab, $grant);
        }
        $browser->random(['Authorization', 'authorization', 'installationUrl']);
        $browser->random(['uuid', 'redirect', 'name', 'custom_labels', 'fqdn', 'config_hash', 'container_name', 'postgres_password', 'redis_password', 'mysql_password', 'mysql_root_password', 'mongo_initdb_root_password', 'encrypted', 'docker_compose',
            'manual_webhook_secret_github', 'manual_webhook_secret_gitlab', 'manual_webhook_secret_bitbucket', 'manual_webhook_secret_gitea'], false);
        $browser->outside(ssh: $ssh, http: $http);
        accountLogin($browser, $user);
        $browser->visit('/projects');
        $request($browser);
    });
}

const CREATE_FORM = ['build_pack' => 'railpack', 'port' => 3000, 'base_directory' => '/', 'publish_directory' => null, 'docker_compose_location' => '/docker-compose.yaml', 'destination' => 'network:Node 10'];
const CREATE_SCAN = '{"dockerfiles":["app/Dockerfile","Dockerfile"],"dockerfilePorts":{"Dockerfile":8080,"app/Dockerfile":null},"dockerComposeFiles":["compose.yaml"],"envFiles":{".env.example":"A=1\nB=\"two\"\n# note\n"},"configFile":"coolify.json"}';

function gitHubReplies(): array
{
    $page = fn (int $total, array $repositories): string => json_encode(['total_count' => $total, 'repositories' => $repositories]);
    $repository = fn (int $id, string $name): array => ['id' => $id, 'name' => $name, 'full_name' => "acme/$name", 'owner' => ['login' => 'acme'], 'default_branch' => 'trunk'];

    return optionalReplies([
        ['match' => 'access_tokens', 'status' => 201, 'body' => '{"token":"t"}'],
        ['match' => 'installation/repositories', 'status' => 200, 'body' => $page(3, [$repository(3, 'web'), $repository(2, 'Api'), $repository(1, 'docs10')])],
        ['match' => '/branches/main', 'status' => 200, 'headers' => ['X-RateLimit-Remaining' => '58', 'X-RateLimit-Reset' => '1893456000'], 'body' => '{"name":"main"}'],
        ['match' => '/branches/missing', 'status' => 404, 'headers' => ['X-RateLimit-Remaining' => '57', 'X-RateLimit-Reset' => '1893456000'], 'body' => '{"message":"Branch not found"}'],
        ['match' => '/branches', 'status' => 200, 'body' => json_encode([['name' => 'trunk'], ['name' => 'Feature/1'], ['name' => 'main']])],
    ]);
}

function gitLabReplies(): array
{
    return optionalReplies([
        ['match' => 'gitlab.com/api/v4/projects/4', 'status' => 200, 'body' => json_encode([['name' => 'main'], ['name' => 'dev']])],
        ['match' => 'gitlab.com', 'status' => 200, 'body' => json_encode([['id' => 4, 'name' => 'Web', 'path_with_namespace' => 'acme/web', 'default_branch' => 'main'], ['id' => 5, 'name' => 'api', 'path_with_namespace' => 'acme/api', 'default_branch' => null]])],
        ['match' => 'gitea.com/api/v1/repos', 'status' => 200, 'body' => json_encode([['name' => 'main'], ['name' => 'dev']])],
        ['match' => 'gitea.com', 'status' => 200, 'body' => json_encode(['ok' => true, 'data' => [['id' => 4, 'name' => 'Web', 'full_name' => 'acme/web', 'default_branch' => 'main', 'owner' => ['login' => 'acme']]]])],
    ]);
}

/** Only Go asks the Git App for the repository of a new application. */
function repositoryReplies(): array
{
    return optionalReplies([
        ['match' => 'access_tokens', 'status' => 201, 'body' => '{"token":"t"}'],
        ['match' => 'api.github.com/repos/acme/web', 'status' => 200, 'body' => '{"id":3,"full_name":"acme/web"}'],
        ['match' => 'gitlab.com/api/v4/projects/acme%2Fweb', 'status' => 200, 'body' => '{"id":4,"path_with_namespace":"acme/web"}'],
        ['match' => 'gitea.com/api/v1/repos/acme/web', 'status' => 200, 'body' => '{"id":4,"full_name":"acme/web","owner":{"login":"acme"}}'],
    ]);
}

describe('create page', function () {
    it('shows each step', function (string $user) {
        createIn(function (LaravelGoWebBrowser $browser) {
            $ten = networkOf('Node 10');
            $browser->visit(CREATE_PAGE);
            $browser->visit(CREATE_PAGE, ['X-Inertia-Partial-Component' => 'Project/Resource/Create', 'X-Inertia-Partial-Data' => 'catalog']);
            foreach (['type=postgresql&server_id='.Server::where('name', 'Node 10')->value('id')."&destination=$ten", 'type=redis&server_id=9999&destination=x', "type=postgresql&destination=$ten&database_image=postgres:17-alpine",
                "type=mysql&destination=$ten", "type=one-click-service-ghost&destination=$ten", "type=one-click-service-none&destination=$ten", "type=nothing&destination=$ten",
                'type=mysql&destination=none', 'type=mysql&destination='.networkOf('Foreign'), 'type[]=mysql&destination[]=x'] as $query) {
                $browser->visit(CREATE_PAGE."?$query");
            }
            $browser->visit(CREATE_PAGE."?type=postgresql&destination=$ten&database_image=%3Bid", ['Accept' => 'application/json']);
            foreach (['project-none/environment/env-staging', 'project-shop/environment/none', 'project-cars/environment/env-cars', 'project-shop/environment/env-production'] as $path) {
                $browser->visit("/project/$path/new");
            }
        }, $user);
    })->with(LARAVEL_GO_WEB_ACCESS);

    it('shows each form', function (string $flow, string $user = 'owner') {
        createIn(function (LaravelGoWebBrowser $browser) use ($flow) {
            $browser->visit(CREATE_PAGE."?type=$flow&destination=".networkOf('Node 10'));
            $browser->visit(CREATE_PAGE."?type=$flow&server_id=1&destination=".networkOf('Node 10'));
        }, $user);
    })->with(['public', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'private-deploy-key', 'dockerfile', 'docker-image', 'docker-compose-empty', 'static-archive',
        'granted key' => ['private-deploy-key', 'granted'], 'granted app' => ['private-gh-app', 'granted']]);

    it('creates a database or a service', function (string $path, array $form, string $user = 'owner', array $grant = []) {
        createIn(fn (LaravelGoWebBrowser $browser) => $browser->post(CREATE_PAGE.$path, fillCreate($form), CREATE_JSON), $user, grant: $grant);
    })->with(function () {
        $place = ['destination' => 'network:Node 10'];
        $choose = [...$place, 'server_id' => 'server:Node 10'];
        foreach (['mysql', 'mariadb', 'mongodb', 'keydb', 'dragonfly', 'clickhouse', 'sqlite', 'influxdb'] as $type) {
            yield "store $type" => ['', ['type' => $type, ...$place]];
        }
        yield from [
            'store postgresql' => ['', ['type' => 'postgresql', 'database_image' => 'postgres:17-alpine', ...$place]], 'store postgresql without an image' => ['', ['type' => 'postgresql', ...$place]],
            'store redis' => ['', ['type' => 'redis', 'database_image' => 'redis:7.2', ...$place]], 'store bad image' => ['', ['type' => 'redis', 'database_image' => ';id', ...$place]],
            'store service' => ['', ['type' => 'one-click-service-ghost', ...$place]], 'store unknown service' => ['', ['type' => 'one-click-service-none', ...$place]], 'store form' => ['', ['type' => 'public', ...$place]],
            'store nothing' => ['', []], 'store lists' => ['', ['type' => ['a'], 'destination' => ['a'], 'database_image' => ['a']]], 'store foreign network' => ['', ['type' => 'mysql', 'destination' => 'network:Foreign']],
            'store by a member' => ['', ['type' => 'mysql', ...$place], 'member'], 'store with a grant' => ['', ['type' => 'mysql', ...$place], 'granted'],
            'store with a place' => ['', ['type' => 'mysql', ...$place], 'granted', ['team', 'team', 'write']],
            'choose mysql' => ['/choose', ['type' => 'mysql', ...$choose]], 'choose PostgreSQL' => ['/choose', ['type' => 'PostgreSQL', 'database_image' => 'postgres:17', ...$choose]], 'choose without an image' => ['/choose', ['type' => 'redis', ...$choose]],
            'choose service' => ['/choose', ['type' => 'one-click-service-ghost', ...$choose]], 'choose public' => ['/choose', ['type' => 'public', ...$choose]], 'choose nothing' => ['/choose', []],
            'choose bad types' => ['/choose', ['type' => str_repeat('a', 256), 'server_id' => -1, 'destination' => 5]], 'choose a build server' => ['/choose', ['type' => 'mysql', 'server_id' => 'server:builder', 'destination' => 'network:builder']],
            'choose a swarm' => ['/choose', ['type' => 'mysql', 'server_id' => 'server:swarm', 'destination' => 'x']], 'choose an unusable server' => ['/choose', ['type' => 'mysql', 'server_id' => 'server:gone', 'destination' => 'network:gone']],
            'choose a foreign server' => ['/choose', ['type' => 'mysql', 'server_id' => 'server:Foreign', 'destination' => 'network:Foreign']], 'choose another network' => ['/choose', ['type' => 'mysql', 'server_id' => 'server:Node 10', 'destination' => 'network:node 2']],
            'choose by a member' => ['/choose', ['type' => 'mysql', ...$choose], 'member'], 'choose with a grant' => ['/choose', ['type' => 'mysql', ...$choose], 'granted'],
        ];
    });

    it('refuses other places', function (string $user, string $place) {
        createIn(function (LaravelGoWebBrowser $browser) use ($place) {
            foreach (['', '/choose', '/public', '/scan', '/config-plan', '/config-create', '/repositories', '/branches', '/application', '/static-archive/prepare-s3'] as $path) {
                $browser->post("/project/$place/new$path", [], CREATE_JSON);
                $browser->post("/project/$place/new$path", [], [...CREATE_JSON, 'X-XSRF-TOKEN' => null]);
            }
        }, $user);
    })->with([['owner', 'project-cars/environment/env-cars'], ['owner', 'project-shop/environment/none'], ['member', 'project-shop/environment/env-staging'], ['granted', 'project-shop/environment/env-production']]);
});

describe('create requests', function () {
    it('ask the Git host', function (string $path, array $form, array $http, string $user = 'owner') {
        createIn(fn (LaravelGoWebBrowser $browser) => $browser->post(CREATE_PAGE.$path, $form, CREATE_JSON), $user, $http);
    })->with([
        'public' => ['/public', ['repository_url' => 'https://github.com/acme/web', 'git_branch' => 'main'], gitHubReplies()], 'public tree' => ['/public', ['repository_url' => 'https://github.com/acme/web/tree/main/apps/site'], gitHubReplies()],
        'public missing branch' => ['/public', ['repository_url' => 'https://github.com/acme/web/tree/missing'], gitHubReplies()], 'public other host' => ['/public', ['repository_url' => 'https://git.example.com/acme/web.git'], []],
        'public git protocol' => ['/public', ['repository_url' => 'git://git.example.com:9418/acme/web.git'], []], 'public git protocol without a path' => ['/public', ['repository_url' => 'git://git.example.com:~acme/web.git'], []],
        'public ssh' => ['/public', ['repository_url' => 'git@github.com:acme/web.git'], gitHubReplies()], 'public empty' => ['/public', ['repository_url' => ''], []], 'public absent' => ['/public', [], []],
        'public bad' => ['/public', ['repository_url' => 'https://github.com/acme/web;id'], []], 'public lists' => ['/public', ['repository_url' => ['a'], 'rate_limit_remaining' => 'x', 'git_branch' => ['b']], []],
        'public GitLab' => ['/public', ['repository_url' => 'https://gitlab.com/acme/web/-/tree/dev/app'], []], 'public by a grant' => ['/public', ['repository_url' => 'https://github.com/acme/web'], gitHubReplies(), 'granted'],
        'GitHub repositories' => ['/repositories', ['provider' => 'github', 'app_id' => 5], gitHubReplies()], 'GitHub refused' => ['/repositories', ['provider' => 'github', 'app_id' => 5], [['match' => 'access_tokens', 'status' => 401, 'body' => '{"message":"Bad <b>"}'], ['match' => '/zen', 'optional' => true, 'status' => 200, 'body' => 'x']]],
        'GitLab repositories' => ['/repositories', ['provider' => 'gitlab', 'app_id' => 6], gitLabReplies()], 'Gitea repositories' => ['/repositories', ['provider' => 'gitea', 'app_id' => 7], gitLabReplies()],
        'GitLab refused' => ['/repositories', ['provider' => 'gitlab', 'app_id' => 6], [['match' => 'gitlab', 'status' => 500, 'body' => 'x']]], 'foreign repositories' => ['/repositories', ['provider' => 'github', 'app_id' => 9], []],
        'bad provider' => ['/repositories', ['provider' => 'svn', 'app_id' => 'x'], []], 'repositories by a member with a grant' => ['/repositories', ['provider' => 'github', 'app_id' => 5], gitHubReplies(), 'granted'],
        'GitHub branches' => ['/branches', ['provider' => 'github', 'app_id' => 5, 'owner' => 'acme', 'repository' => 'web', 'default_branch' => 'main'], gitHubReplies()],
        'GitHub other default' => ['/branches', ['provider' => 'github', 'app_id' => 5, 'owner' => 'acme', 'repository' => 'web', 'default_branch' => 'none'], gitHubReplies()], 'GitHub without a repository' => ['/branches', ['provider' => 'github', 'app_id' => 5], []],
        'GitLab branches' => ['/branches', ['provider' => 'gitlab', 'app_id' => 6, 'repository_id' => 4], gitLabReplies()], 'Gitea branches' => ['/branches', ['provider' => 'gitea', 'app_id' => 7, 'path' => 'acme/web'], gitLabReplies()],
        'Gitea without a path' => ['/branches', ['provider' => 'gitea', 'app_id' => 7], gitLabReplies()], 'bad branches' => ['/branches', ['provider' => 'github', 'app_id' => 5, 'owner' => 'a/b', 'repository' => 'c;d', 'path' => str_repeat('a', 1025)], []],
        'foreign branches' => ['/branches', ['provider' => 'github', 'app_id' => 9, 'owner' => 'a', 'repository' => 'b'], []],
    ]);

    it('scan the repository', function (string $path, array $form, string $user = 'owner', string $scan = CREATE_SCAN) {
        createIn(fn (LaravelGoWebBrowser $browser) => $browser->post(CREATE_PAGE.$path, fillCreate(['flow' => 'public', 'repository_url' => 'https://github.com/acme/web', 'git_branch' => 'main', 'destination' => 'network:Node 10', ...$form]), CREATE_JSON),
            $user, gitHubReplies(), [['match' => 'ls-tree', 'stdout' => $scan, 'optional' => true]]);
    })->with(function () {
        $file = ['config_file' => 'coolify.json', 'config_source' => 'file'];
        $commit = str_repeat('a', 40);
        $config = "$commit\n".base64_encode(json_encode(['version' => 1, 'resources' => ['web' => ['type' => 'application', 'build' => ['pack' => 'dockerimage'], 'image' => ['name' => 'nginx'], 'ports' => ['exposes' => '80']]], 'environments' => ['staging' => ['branch' => 'main']]]));

        return [
            'found' => ['/scan', []], 'in a folder' => ['/scan', ['base_directory' => '/app']], 'nothing' => ['/scan', [], 'owner', '{}'], 'broken answer' => ['/scan', [], 'owner', 'fatal: x'],
            'without a server' => ['/scan', ['destination' => '']], 'foreign server' => ['/scan', ['destination' => 'network:Foreign']], 'bad branch' => ['/scan', ['git_branch' => 'a..b;c']], 'bad folder' => ['/scan', ['base_directory' => '/../etc']],
            'bad flow' => ['/scan', ['flow' => 'svn', 'github_app_id' => 'x']], 'app' => ['/scan', ['flow' => 'private-gh-app', 'github_app_id' => 5, 'owner' => 'acme', 'repository' => 'web']], 'foreign app' => ['/scan', ['flow' => 'private-gh-app', 'github_app_id' => 9]],
            'key' => ['/scan', ['flow' => 'private-deploy-key', 'private_key_id' => 'key:Git key', 'repository_url' => 'git@git.example.com:acme/web.git']], 'foreign key' => ['/scan', ['flow' => 'private-deploy-key', 'private_key_id' => 'key:Garage key', 'repository_url' => 'git@git.example.com:a/b.git']],
            'key by a grant' => ['/scan', ['flow' => 'private-deploy-key', 'private_key_id' => 'key:Git key', 'repository_url' => 'git@git.example.com:acme/web.git'], 'granted'], 'scan by a grant' => ['/scan', [], 'granted'],
            'plan' => ['/config-plan', $file, 'owner', $config], 'plan of a template' => ['/config-plan', [...$file, 'config_source' => 'template'], 'owner', $config], 'plan without a file' => ['/config-plan', $file, 'owner', "$commit\n".RepositoryFileReader::MISSING], 'plan of a large file' => ['/config-plan', $file, 'owner', "$commit\n".RepositoryFileReader::TOO_LARGE], 'plan without a commit' => ['/config-plan', $file, 'owner', 'fatal: x'], 'plan nothing' => ['/config-plan', []],
            'plan by a grant' => ['/config-plan', $file, 'granted', $config], 'create link' => ['/config-create', $file, 'owner', $config], 'create template' => ['/config-create', [...$file, 'config_source' => 'template'], 'owner', $config],
            'create by a grant' => ['/config-create', [...$file, 'config_source' => 'template'], 'granted', $config], 'create bad commit' => ['/config-create', [...$file, 'commit' => 'x']], 'create without a file' => ['/config-create', $file, 'owner', "$commit\n".RepositoryFileReader::MISSING], 'create the planned commit' => ['/config-create', [...$file, 'config_source' => 'template', 'commit' => $commit], 'owner', $config], 'create another commit' => ['/config-create', [...$file, 'config_source' => 'template', 'commit' => str_repeat('b', 40)], 'owner', $config],
        ];
    });
});

describe('create application', function () {
    it('answers the form', function (string $flow, array $form, string $user = 'owner', array $http = [], array $ssh = []) {
        createIn(function (LaravelGoWebBrowser $browser) use ($flow, $form, $http) {
            $browser->post(CREATE_PAGE.'/application', fillCreate(['flow' => $flow, ...$form]), CREATE_JSON);
            if ($http !== []) {
                $browser->onlyGoAsks('~acme(/|%2F)web~');
            }
        }, $user, $http, $ssh);
    })->with(function () {
        $public = [...CREATE_FORM, 'repository_url' => 'https://github.com/acme/web', 'git_branch' => 'main', 'isStatic' => false];
        $app = [...CREATE_FORM, 'app_id' => 5, 'repository_id' => 3, 'owner' => 'acme', 'repository' => 'web', 'git_branch' => 'main', 'is_static' => false];
        $git = [...CREATE_FORM, 'repository_id' => 4, 'path' => 'acme/web', 'git_branch' => 'main', 'is_static' => false];
        $key = [...CREATE_FORM, 'private_key_id' => 'key:Git key', 'repository_url' => 'git@git.example.com:acme/web.git', 'branch' => 'main', 'is_static' => false];
        $place = ['destination' => 'network:Node 10'];
        $compose = "services:\n  web:\n    image: nginx\n    environment:\n      - SERVICE_URL_WEB\n      - TOKEN=x\n    volumes:\n      - data:/data\nvolumes:\n  data:\n";

        // An intended difference: Go generates no domain for a Docker Compose application.
        return [
            'no flow' => ['', []], 'wrong flow' => ['svn', []],
            'public' => ['public', $public], 'public static' => ['public', [...$public, 'isStatic' => true, 'publish_directory' => '/dist', 'build_pack' => 'static']], 'public dockerfile' => ['public', [...$public, 'build_pack' => 'dockerfile', 'base_directory' => '/app/']],
            'public other host' => ['public', [...$public, 'repository_url' => 'https://git.example.com/acme/web.git']],
            'public imported' => ['public', [...$public, 'envImported' => true, 'envExampleVars' => ['A' => '1', 'B' => '', 'bad key' => 'x', 'PORT' => '5', '7' => 'x']]], 'public number' => ['public', [...$public, 'envImported' => true, 'envExampleVars' => ['A' => 1]]],
            'public variables' => ['public', [...$public, 'envImported' => true, 'envExampleVars' => [['key' => 'A', 'value' => '1'], ['key' => 'B', 'value' => ''], ['key' => 'bad key', 'value' => 'x']]]],
            'public invalid' => ['public', [...$public, 'repository_url' => 'https://github.com/a/b;id', 'port' => 'x', 'git_branch' => 'a b', 'publish_directory' => 'x;y']], 'public empty' => ['public', []], 'public foreign network' => ['public', [...$public, 'destination' => 'network:Foreign']],
            'public by a member' => ['public', $public, 'member'], 'public by a grant' => ['public', $public, 'granted'],
            'app' => ['private-gh-app', $app, 'owner', repositoryReplies()], 'app static' => ['private-gh-app', [...$app, 'is_static' => true, 'publish_directory' => '/dist'], 'owner', repositoryReplies()], 'app invalid' => ['private-gh-app', [...$app, 'owner' => 'a/b']], 'foreign app' => ['private-gh-app', [...$app, 'app_id' => 9]],
            'app by a grant' => ['private-gh-app', $app, 'granted'], 'app bad branch' => ['private-gh-app', [...$app, 'git_branch' => 'a..b']],
            'GitLab' => ['private-gitlab-app', [...$git, 'app_id' => 6], 'owner', repositoryReplies()], 'GitLab without a path' => ['private-gitlab-app', [...$git, 'app_id' => 6, 'path' => '']],
            'Gitea' => ['private-gitea-app', [...$git, 'app_id' => 7], 'owner', repositoryReplies()], 'Gitea by a grant' => ['private-gitea-app', [...$git, 'app_id' => 7], 'granted'], 'missing Gitea' => ['private-gitea-app', [...$git, 'app_id' => 99]],
            'key' => ['private-deploy-key', $key], 'key for GitHub' => ['private-deploy-key', [...$key, 'repository_url' => 'https://github.com/acme/web']], 'foreign key' => ['private-deploy-key', [...$key, 'private_key_id' => 'key:Garage key']],
            'key invalid' => ['private-deploy-key', [...$key, 'repository_url' => 'x', 'branch' => '', 'port' => '', 'base_directory' => 'a;b', 'docker_compose_location' => '../x']], 'key by a grant' => ['private-deploy-key', $key, 'granted'],
            'Dockerfile' => ['dockerfile', ['dockerfile' => "FROM nginx\nEXPOSE 8080\nHEALTHCHECK CMD true", ...$place]], 'Dockerfile without a port' => ['dockerfile', ['dockerfile' => 'FROM nginx', ...$place]], 'no Dockerfile' => ['dockerfile', $place],
            'Dockerfile without a network' => ['dockerfile', ['dockerfile' => 'FROM nginx']], 'Dockerfile by a member' => ['dockerfile', ['dockerfile' => 'FROM nginx', ...$place], 'member'],
            'image' => ['docker-image', ['imageName' => 'nginx', 'imageTag' => 'stable', ...$place]], 'image reference' => ['docker-image', ['imageName' => 'ghcr.io/acme/web:1.2', ...$place]],
            'image digest' => ['docker-image', ['imageName' => 'nginx@sha256:'.str_repeat('ab', 32), ...$place]], 'image with both' => ['docker-image', ['imageName' => 'nginx', 'imageTag' => '1', 'imageSha256' => str_repeat('ab', 32), ...$place]],
            'image invalid' => ['docker-image', ['imageName' => 'a b', 'imageTag' => ';', 'imageSha256' => 'x', ...$place]], 'no image' => ['docker-image', $place],
            'compose' => ['docker-compose-empty', ['dockerComposeRaw' => $compose, ...$place]], 'compose invalid' => ['docker-compose-empty', ['dockerComposeRaw' => 'a: [', ...$place]], 'compose without services' => ['docker-compose-empty', ['dockerComposeRaw' => 'a: 1', ...$place]],
            'compose attack' => ['docker-compose-empty', ['dockerComposeRaw' => "services:\n  'a;id':\n    image: x\n", ...$place]], 'no compose' => ['docker-compose-empty', $place], 'compose without a network' => ['docker-compose-empty', ['dockerComposeRaw' => $compose]],
            'compose by a grant' => ['docker-compose-empty', ['dockerComposeRaw' => $compose, ...$place], 'granted'],
            'archive without an upload' => ['static-archive', $place], 'archive with an unknown upload' => ['static-archive', ['uploadId' => 'none', ...$place]], 'archive without a network' => ['static-archive', ['uploadId' => 'none']],
        ];
    });

    it('prepares an upload', function (string $user, bool $storage) {
        createIn(function (LaravelGoWebBrowser $browser) use ($storage) {
            if ($storage) {
                DB::table('instance_settings')->update(['upload_s3_storage_id' => DB::table('s3_storages')->insertGetId(['uuid' => 'uploads', 'name' => 'uploads', 'region' => 'eu', 'key' => encrypt('k', false), 'secret' => encrypt('s', false),
                    'bucket' => 'bucket', 'endpoint' => 'https://s3.example.com', 'team_id' => 0, 'is_usable' => true, 'created_at' => now(), 'updated_at' => now()])]);
            }
            $browser->random(['upload_id', 'url', 'expires_at']);
            $browser->post(CREATE_PAGE.'/static-archive/prepare-s3', [], CREATE_JSON);
        }, $user);
    })->with(['owner', 'member', 'granted'])->with(['storage' => [true], 'no storage' => [false]]);
});
