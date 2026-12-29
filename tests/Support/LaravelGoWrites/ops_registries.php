<?php

use App\Enums\ServerRole;
use App\Models\Application;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use Illuminate\Support\Str;
use Tests\Support\LaravelGoWrites\Support\Calls;
use Tests\Support\LaravelGoWrites\Support\Fixtures;

/** The Docker registry logins of a server, and the resources that use each registry. */
return [
    'fixtures' => function (object $f): void {
        $token = $f->user->createToken('server', ['root'], teamId: $f->team->id);
        $token->accessToken->update(['scopes' => [['scope' => 'server', 'uuid' => $f->server->uuid]]]);
        $f->tokens['server'] = $token->plainTextToken;
        $f->tokens['writeDeploy'] = $f->user->createToken('writeDeploy', ['write', 'deploy'], teamId: $f->team->id)->plainTextToken;
        $f->tokens['sensitive'] = $f->user->createToken('sensitive', ['read', 'read:sensitive'], teamId: $f->team->id)->plainTextToken;
        $f->tokens['memberSensitive'] = $f->member->createToken('memberSensitive', ['read', 'read:sensitive'], teamId: $f->team->id)->plainTextToken;
        $f->key = PrivateKey::factory()->create(['team_id' => $f->team->id, 'uuid' => 'store-key']);
        $f->server->update(['private_key_id' => $f->key->id]);
        $make = function (string $name, string $ip, array $settings = [], array $attributes = []) use ($f): Server {
            $server = Server::factory()->create($attributes + ['uuid' => "store-$name", 'team_id' => $f->team->id, 'name' => $name, 'ip' => $ip, 'private_key_id' => $f->key->id]);
            $server->settings->forceFill($settings + ['is_reachable' => true, 'is_usable' => true])->save();

            return $server;
        };
        $make('down', '10.0.1.1', ['is_reachable' => false]);
        $make('rootless', '10.0.1.2', [], ['user' => 'deployer']);
        $make('builder', '10.0.1.3', ['server_role' => ServerRole::BUILD]);
        $deploy = $make('deploy-only', '10.0.1.4', ['server_role' => ServerRole::DEPLOYMENT]);

        $f->application->update(['docker_registry_image_name' => 'ghcr.io/acme/web']);
        $app = fn (string $name, ?string $image, array $attributes = []): Application => Application::factory()->create($attributes + $f->location + ['uuid' => 'store-'.Str::slug($name), 'name' => $name, 'docker_registry_image_name' => $image, 'build_pack' => 'dockerfile']);
        $wanted = $app('Zeta wanted', 'Registry.Example.com:5000/zeta');
        $wanted->settings->update(['is_build_server_enabled' => true]);
        $app('blank', '');
        $app('image', 'index.docker.io/acme/image', ['build_pack' => 'dockerimage'])->settings->update(['is_build_server_enabled' => true]);
        $app('compose', 'acme/compose', ['build_pack' => 'dockercompose'])->settings->update(['is_build_server_enabled' => true]);
        $elsewhere = ['destination_id' => $deploy->standaloneDockers()->firstOrFail()->id];
        $app('alpha', 'localhost/alpha', $elsewhere);
        $extra = $app('extra', 'quay.io/acme/extra', $elsewhere);
        $extra->additional_servers()->attach($f->server->id, ['standalone_docker_id' => $f->destination->id]);
        $app('gone', 'gone.example.com/x')->delete();

        Fixtures::database($f, 'redis', ['image' => "registry.example.com/redis:7&<b>'x'</b>"]);
        Fixtures::database($f, 'mysql', ['image' => 'docker.io/library/mysql:8']);
        foreach (['quay.io/a', 'quay.io/b', 'postgres:16'] as $i => $image) {
            ServiceApplication::forceCreate(['uuid' => "store-container-$i", 'service_id' => $f->service->id, 'name' => "app$i", 'image' => $image]);
        }
        ServiceDatabase::forceCreate(['uuid' => 'store-container-db', 'service_id' => $f->service->id, 'name' => 'db', 'image' => 'gcr.io/db']);

        // The server that runs Coolify, with the database of the instance.
        $local = $make('localhost', '10.0.1.9', [], ['id' => 0, 'uuid' => 'root-localhost', 'team_id' => 0]);
        $project = Project::factory()->create(['uuid' => 'root-project', 'team_id' => 0]);
        StandalonePostgresql::forceCreate(['id' => 0, 'uuid' => 'coolify-db', 'name' => 'coolify-db', 'image' => 'postgres:15-alpine', 'postgres_user' => 'coolify', 'postgres_password' => 'store-secret', 'postgres_db' => 'coolify', 'environment_id' => $project->environments()->sole()->id, 'destination_id' => StandaloneDocker::where('server_id', $local->id)->firstOrFail()->id, 'destination_type' => StandaloneDocker::class]);
    },
    'run' => function (object $f, Calls $call): void {
        $all = '/api/v1/servers';
        $url = "$all/{$f->server->uuid}/registries";
        $login = ['registry' => 'ghcr.io', 'username' => 'acme', 'password' => 'store-p@ss "w\'ord$x'];
        foreach ([['GET', '', null, ['read' => 403, 'writeDeploy' => 403, 'memberSensitive' => 403]], ['POST', '', $login, ['write' => 403, 'deploy' => 403]], ['POST', '/ghcr.io/check', null, ['write' => 403, 'deploy' => 403]], ['DELETE', '/ghcr.io', null, ['writeDeploy' => 403]]] as [$method, $path, $body, $roles]) {
            foreach ($roles + ['anonymous' => 401, 'member' => 403, 'granted' => 403, 'scoped' => 403, 'foreign' => 404] as $role => $status) {
                $call($method, $url.$path, $body, $status, $role);
            }
            $call($method, "$all/{$f->other->server->uuid}/registries$path", $body, 404);
            $call($method, "$all/store-down/registries$path", $body, $method === 'GET' ? 200 : 400);
        }

        // List
        $auth = fn (string $text): array => ['auth' => base64_encode($text)];
        $config = json_encode(['auths' => [
            'https://index.docker.io/v1/' => $auth('hub:store-pass'), 'GHCR.io' => ['username' => 'named'] + $auth('other:store-pass'), 'quay.io' => ['auth' => 'not base64!'], 'https://ghcr.io/v2' => $auth('second:x'),
            'bad_host' => $auth('a:b'), 'empty.example.com' => new stdClass, 'nocolon.example.com' => $auth('nocolon'), 'noname.example.com' => $auth(':x'), 'binary.example.com' => $auth("\xff:x"), '[2a01:4f8::1]:5000' => $auth('six:x'), 'text.example.com' => 'x',
        ], 'credHelpers' => ['public.ecr.aws' => 'ecr-login', 'ghcr.io' => 'gh'], 'credsStore' => 'pass']);
        foreach ([$config, '', 'not json', '[]', '"text"', '{"auths":[],"credHelpers":"x"}'] as $text) {
            $call->outside(ssh: [['match' => 'config.json', 'stdout' => $text]]);
            $call('GET', $url, null, 200);
        }
        $call->outside(ssh: [['match' => 'config.json', 'stdout' => $config]]);
        $call('GET', $url, null, 200, 'sensitive');
        $call('GET', $url, null, 403, 'server');
        foreach (['store-rootless', 'store-builder', 'store-deploy-only'] as $name) {
            $call('GET', "$all/$name/registries", null, 200);
        }
        $call('GET', "$all/root-localhost/registries", null, 200, 'instance');
        $call->outside(ssh: [['match' => 'config.json', 'exit_code' => 1, 'stderr' => 'Permission denied']]);
        $call('GET', $url, null, 200);

        // Login
        $call->outside();
        $call('POST', $url, [], 400);
        foreach ([
            ['x' => 1], ['registry' => 'https://'] + $login, ['registry' => 'bad host'] + $login, ['registry' => "a';id"] + $login, ['registry' => 5] + $login, ['registry' => str_repeat('a', 256)] + $login,
            ['username' => 'a b'] + $login, ['username' => ''] + $login, ['username' => 5, 'password' => 5] + $login, ['username' => str_repeat('a', 256), 'password' => str_repeat('a', 20001)] + $login, $login + ['email' => 'x'],
        ] as $body) {
            $call('POST', $url, $body, 422);
        }
        $call('POST', "$all/missing/registries", ['x' => 1], 422);
        $call('POST', $url, $login, 200);
        $call('POST', $url, ['registry' => 'HTTPS://Registry.Example.com:5000/v2/', 'username' => 'robot$acme\'x'] + $login, 200, 'writeDeploy');
        $call('POST', $url, ['registry' => 'https://index.docker.io/v1/'] + $login, 200, 'root');
        $call('POST', "$all/store-rootless/registries", $login, 200);
        $errors = [
            ['exit_code' => 1, 'stderr' => "WARNING! Using --password\nError response from daemon: Get \"https://ghcr.io/v2/\": denied: denied\nmore"],
            ['exit_code' => 1, 'stdout' => 'plain problem', 'stderr' => "Info -> x\nLogin did not succeed, error: no basic auth store-secret-word\r\nhttps://docs.docker.com/go/credential-stores/"],
            ['exit_code' => 5], ['exit_code' => 255, 'stderr' => 'ssh: connect to host 10.0.0.1 port 22: Connection refused'], ['exit_code' => 124],
            ['exit_code' => 1, 'stderr' => 'Error: Cannot perform an interactive login from a non TTY device'],
            ['exit_code' => 1, 'stderr' => 'Error: cannot perform an interactive login from a non TTY device'],
        ];
        foreach ($errors as $error) {
            $call->outside(ssh: [['match' => 'docker --config'] + $error]);
            $call('POST', $url, ['password' => 'store-secret-word'] + $login, 400);
            $call('POST', "$url/ghcr.io/check", null, 400);
            $call('DELETE', "$url/ghcr.io", null, 400);
        }

        // Check and logout
        $call->outside();
        foreach (['bad_host', '%20', 'a%27b', str_repeat('a', 256)] as $registry) {
            $call('POST', "$url/$registry/check", null, 422);
            $call('DELETE', "$all/missing/registries/$registry", null, 422);
        }
        foreach (['ghcr.io', 'GHCR.IO', 'docker.io', 'index.docker.io', 'registry.example.com:5000', '%5B2a01:4f8::1%5D:5000'] as $registry) {
            $call('POST', "$url/$registry/check", null, 200, 'writeDeploy');
            $call('DELETE', "$url/$registry", null, 200);
        }
        $call('POST', "$all/store-rootless/registries/ghcr.io/check", null, 200);
        $call('DELETE', "$all/store-rootless/registries/ghcr.io", null, 200, 'root');
    },
];
