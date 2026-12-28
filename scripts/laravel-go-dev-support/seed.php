<?php

use App\Models\Application;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledTask;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\Tag;
use App\Models\User;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Process;

require 'vendor/autoload.php';
$app = require 'bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();

final class ReadbackFailure extends RuntimeException {}

function check(bool $ok, string $reason): void
{
    if (! $ok) {
        throw new ReadbackFailure($reason);
    }
}

function seedDevelopmentProject(StandaloneDocker $destination): array
{
    // One writer per dev database. Never change an existing user's project.
    DB::select("SELECT pg_advisory_xact_lock(hashtext('coolify-laravel-go-dev'))");
    $name = 'Laravel Go readback';
    $marker = 'Synthetic development fixtures for scripts/seed-laravel-go-dev';
    $email = 'go-readback@example.invalid';
    $project = Project::whereTeamId(0)->whereName($name)->first();
    $user = User::whereEmail($email)->first();
    if (! $project && ! $user) {
        $user = User::forceCreate([
            'email' => $email, 'name' => 'Go readback', 'password' => bcrypt(bin2hex(random_bytes(32))),
        ]);
        $team = $user->teams()->sole();
        Project::create(['team_id' => $team->id, 'name' => $name, 'description' => $marker]);
        $project = Project::create(['team_id' => 0, 'name' => $name, 'description' => $marker]);
        $staging = Environment::create(['project_id' => $project->id, 'name' => 'staging']);
        $location = [
            'environment_id' => $staging->id,
            'destination_id' => $destination->id,
            'destination_type' => $destination->getMorphClass(),
        ];
        $application = Application::forceCreate($location + [
            'name' => 'go-web', 'build_pack' => 'dockerimage', 'ports_exposes' => '80',
            'git_repository' => 'https://example.invalid/demo', 'git_branch' => 'main',
            'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => 'alpine',
        ]);
        $service = Service::forceCreate($location + [
            'name' => 'go-stack', 'server_id' => $destination->server_id,
            'docker_compose_raw' => "services:\n  web:\n    image: nginx:alpine\n",
        ]);
        $service->applications()->create(['name' => 'web', 'image' => 'nginx:alpine']);
        $pg = StandalonePostgresql::forceCreate($location + [
            'name' => 'go-postgres', 'image' => 'postgres:15-alpine',
            'postgres_password' => bin2hex(random_bytes(32)),
        ]);
        $tag = Tag::firstOrCreate(['team_id' => 0, 'name' => 'go-readback']);
        foreach (['application_id' => $application, 'service_id' => $service] as $column => $resource) {
            $resource->tags()->attach($tag);
            ScheduledTask::create([
                $column => $resource->id, 'team_id' => 0, 'name' => 'go-task',
                'enabled' => false, 'frequency' => '0 3 * * *', 'command' => 'true',
            ]);
        }
        ScheduledDatabaseBackup::create([
            'team_id' => 0, 'database_id' => $pg->id, 'database_type' => $pg->getMorphClass(),
            'enabled' => false, 'save_s3' => false, 'frequency' => '0 4 * * *',
        ]);
    }

    check($project?->description === $marker && $user?->name === 'Go readback', 'Fixture collision or incomplete seed');
    $team = $user->teams()->wherePivot('role', 'owner')->sole();
    check($team->id !== 0, 'Expected a separate team');
    $other = Project::whereTeamId($team->id)->whereName($name)->whereDescription($marker)->sole();

    return [$project, $user, $other];
}

function verifyReadback(string $binary, array $groups): void
{
    $db = DB::connection()->getConfig();
    check(isDev() && getenv('DEVELOPMENT_QEMU_INSTANCE')
        && $db['driver'] === 'pgsql' && $db['host'] === 'postgres' && ! isset($db['url'])
        && DB::scalar('select current_schema()') === 'public', 'Expected the local Compose development database');
    $available = ['servers', 'applications', 'services', 'databases', 'destinations', 'tasks', 'backups', 'teams', 'tags', 'notifications', 'envs', 'resources'];
    if ($groups === ['--all']) {
        $groups = $available;
    }
    check(! array_diff($groups, $available), 'Unknown group');
    check(InstanceSettings::findOrFail(0)->is_api_enabled, 'The development API is disabled');
    $owner = User::findOrFail(0);
    $owner->teams()->whereKey(0)->wherePivot('role', 'owner')->sole();
    $server = Server::whereTeamId(0)->findOrFail(0);
    $destination = $server->standaloneDockers()->whereKey(0)->sole();
    [$project, $user, $other] = DB::transaction(fn () => seedDevelopmentProject($destination));

    $staging = $project->environments()->whereName('staging')->sole();
    $application = Application::whereEnvironmentId($staging->id)->whereName('go-web')->sole();
    $service = Service::whereEnvironmentId($staging->id)->whereName('go-stack')->sole();
    $pg = StandalonePostgresql::whereEnvironmentId($staging->id)->whereName('go-postgres')->sole();
    $tokenIds = [];
    try {
        $issue = function (User $actor, int $team, array $abilities) use (&$tokenIds) {
            $token = $actor->createToken('go-readback', $abilities, now()->addMinutes(3), $team);
            $tokenIds[] = $token->accessToken->id;

            return $token->plainTextToken;
        };
        $read = $issue($owner, 0, ['read']);
        $foreign = $issue($user, $other->team_id, ['read']);
        $noAccess = $issue($owner, 0, []);
        $requests = 0;
        $get = function (string $path, ?string $token, int $status = 200) use ($binary, $db, &$requests) {
            $headers = ['Accept' => 'application/json'];
            if ($token !== null) {
                $headers['Authorization'] = 'Bearer '.$token;
            }
            $result = Process::timeout(15)->env([
                'COOLIFY_ROOT' => base_path(),
                'COOLIFY_API_EFFECTS' => 'false',
                'COOLIFY_PROJECT_WRITES' => 'false',
                'COOLIFY_EXTENDED_API' => 'true',
                'COOLIFY_CLOUD' => isCloud() ? 'true' : 'false',
                'APP_KEY' => config('app.key'),
                'COOLIFY_VERSION' => config('constants.coolify.version'),
                'DATABASE_URL' => sprintf('postgres://%s:%s@postgres:5432/%s?sslmode=disable',
                    rawurlencode($db['username']), rawurlencode($db['password']), rawurlencode($db['database'])),
            ])->input(json_encode(['method' => 'GET', 'path' => $path, 'headers' => $headers], JSON_THROW_ON_ERROR))
                ->run([$binary, 'api', '--request']);
            check($result->successful(), "Go request failed for $path");
            $response = json_decode($result->output(), true, flags: JSON_THROW_ON_ERROR);
            $actual = $response['status'];
            check($actual === $status, "$path expected $status, received $actual");
            $requests++;
            if ($status !== 200 || in_array($path, ['/api/health', '/api/v1/health', '/api/v1/version'], true)) {
                return $response['body'];
            }

            return json_decode($response['body'], true, flags: JSON_THROW_ON_ERROR);
        };

        foreach (['/api/health', '/api/v1/health'] as $path) {
            check($get($path, null) === 'OK', 'Health check failed');
        }
        check($get('/api/v1/version', $read) === config('constants.coolify.version'), 'Version mismatch');
        $get('/api/v1/projects', null, 401);
        $get('/api/v1/projects', $noAccess, 403);
        foreach ([$read, $foreign] as $i => $token) {
            $own = $i === 0 ? $project : $other;
            $hidden = $i === 0 ? $other : $project;
            $projects = $get('/api/v1/projects', $token);
            check(array_column($projects, 'uuid') === Project::whereTeamId($own->team_id)->orderBy('id')->pluck('uuid')->all(), 'Team project list mismatch');
            $item = $get("/api/v1/projects/$own->uuid", $token);
            check($item['uuid'] === $own->uuid && $item['name'] === $own->name && $item['team_id'] === $own->team_id, 'Project detail mismatch');
            $envs = $get("/api/v1/projects/$own->uuid/environments", $token);
            check(array_column($envs, 'uuid') === $own->environments()->reorder('id')->pluck('uuid')->all(), 'Environment list mismatch');
            $get("/api/v1/projects/$hidden->uuid", $token, 404);
            $get("/api/v1/projects/$hidden->uuid/environments", $token, 404);
            foreach (['team', 'teams/current'] as $path) {
                check($get("/api/v1/$path", $token)['id'] === $own->team_id, 'Current team mismatch');
            }
            check(array_column($get('/api/v1/teams', $token), 'id') === [$own->team_id], 'Team list mismatch');
        }
        check(in_array('go-readback', array_column($get('/api/v1/tags', $read), 'name'), true), 'Tag missing');
        $resources = $get("/api/v1/servers/$server->uuid/resources", $read);
        $get("/api/v1/servers/$server->uuid/resources", $foreign, 404);
        $expected = $server->definedResources()->mapWithKeys(fn ($row) => [$row->uuid => [$row->name, $row->type()]])->sortKeys();
        $actual = collect($resources)->mapWithKeys(fn ($row) => [$row['uuid'] => [$row['name'], $row['type']]])->sortKeys();
        check(count($resources) === $expected->count() && $expected->all() === $actual->all(), 'PHP and Go inventories differ');
        if (in_array('resources', $groups, true)) {
            $all = collect($get('/api/v1/resources', $read))->keyBy('uuid');
            foreach ($expected as $uuid => [$name, $type]) {
                $row = $all->get($uuid);
                check($row && $row['name'] === $name && $row['type'] === $type, 'Team resource mismatch');
            }
            check($get('/api/v1/resources', $foreign) === [], 'Unexpected foreign team resources');
            $path = "/api/v1/projects/$project->uuid/$staging->uuid";
            $details = $get($path, $read);
            $get($path, $foreign, 404);
            foreach (['applications' => $application, 'services' => $service, 'postgresqls' => $pg] as $kind => $model) {
                check(in_array($model->uuid, array_column($details[$kind], 'uuid'), true), "Missing environment $kind");
            }
            check(! array_key_exists('postgres_password', $details['postgresqls'][0]), 'Unexpected sensitive field');
        }
        $types = array_column($resources, 'type', 'uuid');
        foreach (['application' => $application, 'service' => $service, 'standalone-postgresql' => $pg] as $type => $resource) {
            check(($types[$resource->uuid] ?? null) === $type, "Missing $type");
        }

        foreach (['servers' => $server, 'applications' => $application, 'databases' => $pg, 'services' => $service, 'destinations' => $destination] as $group => $resource) {
            if (in_array($group, $groups, true)) {
                check(in_array($resource->uuid, array_column($get("/api/v1/$group", $read), 'uuid'), true), "Missing resource in $group");
                check($get("/api/v1/$group/$resource->uuid", $read)['uuid'] === $resource->uuid, "Detail mismatch for $group");
                $get("/api/v1/$group/$resource->uuid", $foreign, 404);
            }
        }
        if (in_array('services', $groups, true)) {
            $path = "/api/v1/services/$service->uuid/applications";
            $web = $service->applications()->whereName('web')->sole();
            check(in_array($web->uuid, array_column($get($path, $read), 'uuid'), true), 'Service child missing');
            check($get("$path/$web->uuid", $read)['name'] === 'web', 'Service child detail mismatch');
            $get("$path/$web->uuid", $foreign, 404);
        }
        if (in_array('notifications', $groups, true)) {
            foreach (['email', 'discord', 'slack', 'telegram', 'pushover', 'ntfy', 'gotify', 'webhook'] as $channel) {
                $settings = $get("/api/v1/notifications/$channel", $read);
                check($settings['team_id'] === 0 && ! array_key_exists('smtp_password', $settings), "Notification scope mismatch for $channel");
            }
        }
        if (in_array('envs', $groups, true)) {
            foreach (["projects/$project->uuid", "projects/$project->uuid/environments/$staging->uuid", "applications/$application->uuid", "services/$service->uuid", "databases/$pg->uuid"] as $path) {
                check($get("/api/v1/$path/envs", $read) === [], 'Expected no environment variables in the synthetic resource');
                $get("/api/v1/$path/envs", $foreign, 404);
            }
        }
        if (in_array('teams', $groups, true)) {
            check($get('/api/v1/teams/0', $read)['id'] === 0, 'Root team mismatch');
            $get('/api/v1/teams/0', $foreign, 404);
            foreach (['team/members', 'teams/current/members', 'teams/0/members'] as $path) {
                check(in_array($owner->id, array_column($get("/api/v1/$path", $read), 'id'), true), 'Owner missing');
            }
            $get('/api/v1/teams/0/members', $foreign, 404);
        }
        if (in_array('tags', $groups, true)) {
            foreach (['applications' => $application, 'services' => $service] as $kind => $resource) {
                $tags = $get("/api/v1/$kind/$resource->uuid/tags", $read);
                check(in_array('go-readback', array_column($tags, 'name'), true), "Tag missing on $kind");
            }
        }
        if (in_array('tasks', $groups, true)) {
            foreach (['applications' => $application, 'services' => $service] as $kind => $resource) {
                $path = "/api/v1/$kind/$resource->uuid/scheduled-tasks";
                $tasks = $get($path, $read);
                $get($path, $foreign, 404);
                check(count($tasks) === 1 && $tasks[0]['name'] === 'go-task' && $tasks[0]['enabled'] === false && ! array_key_exists('command', $tasks[0]), "Task mismatch for $kind");
                check($get($path.'/'.$tasks[0]['uuid'].'/executions', $read) === [], "Unexpected task execution for $kind");
            }
        }
        if (in_array('backups', $groups, true)) {
            $backups = $get("/api/v1/databases/$pg->uuid/backups", $read);
            $get("/api/v1/databases/$pg->uuid/backups", $foreign, 404);
            check(count($backups) === 1 && $backups[0]['frequency'] === '0 4 * * *' && $backups[0]['enabled'] === false, 'Backup mismatch');
            check($get("/api/v1/databases/$pg->uuid/backups/".$backups[0]['uuid'].'/executions', $read) === [], 'Unexpected backup execution');
        }
    } finally {
        DB::table('personal_access_tokens')->whereIn('id', $tokenIds)->delete();
    }

    echo "Verified $requests Go reads across two teams and ".count($resources)." localhost resources. Temporary tokens removed.\n";
}

try {
    verifyReadback($argv[1], array_slice($argv, 2));
} catch (Throwable $e) {
    // Database exceptions and response bodies may contain secrets.
    $detail = $e instanceof ReadbackFailure ? $e->getMessage() : $e::class.' on line '.$e->getLine();
    fwrite(STDERR, "Development readback failed. $detail\n");
    exit(1);
}
