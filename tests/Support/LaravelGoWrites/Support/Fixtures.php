<?php

namespace Tests\Support\LaravelGoWrites\Support;

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Models\Tag;
use App\Models\Team;
use App\Models\User;
use Illuminate\Database\Eloquent\Model;

/**
 * The rows that every write case starts with.
 */
final class Fixtures
{
    private const DATABASES = [
        'postgresql' => [StandalonePostgresql::class, ['postgres_user' => 'app', 'postgres_password' => 'store-secret', 'postgres_db' => 'app']],
        'mysql' => [StandaloneMysql::class, ['mysql_root_password' => 'store-root', 'mysql_user' => 'app', 'mysql_password' => 'store-secret', 'mysql_database' => 'app']],
        'mariadb' => [StandaloneMariadb::class, ['mariadb_root_password' => 'store-root', 'mariadb_user' => 'app', 'mariadb_password' => 'store-secret', 'mariadb_database' => 'app']],
        'mongodb' => [StandaloneMongodb::class, ['mongo_initdb_root_username' => 'root', 'mongo_initdb_root_password' => 'store-secret', 'mongo_initdb_database' => 'app']],
        'redis' => [StandaloneRedis::class, []],
        'keydb' => [StandaloneKeydb::class, ['keydb_password' => 'store-secret']],
        'dragonfly' => [StandaloneDragonfly::class, ['dragonfly_password' => 'store-secret']],
        'clickhouse' => [StandaloneClickhouse::class, ['clickhouse_admin_user' => 'app', 'clickhouse_admin_password' => 'store-secret']],
        'influxdb' => [StandaloneInfluxdb::class, ['influxdb_admin_user' => 'app', 'influxdb_admin_password' => 'store-secret', 'influxdb_admin_token' => 'store-token']],
        'sqlite' => [StandaloneSqlite::class, ['image' => 'alpine:3.22']],
    ];

    /**
     * The team "store" with one resource of each kind, the same for $f->other of the team "other", and $f->tokens.
     * UUIDs are readable: "store-application", "other-server".
     */
    public static function seed(): object
    {
        InstanceSettings::forceCreate(['id' => 0, 'is_api_enabled' => true]);
        $root = Team::factory()->create(['id' => 0, 'name' => 'Root']);
        $f = self::team('store');
        $f->other = self::team('other');
        $f->root = $root;
        $f->elsewhere = Project::factory()->create(['uuid' => 'store-elsewhere', 'team_id' => $f->team->id, 'name' => 'Elsewhere']);
        $f->instanceAdmin = User::factory()->create(['name' => 'Root', 'email' => 'root@example.com']);
        $f->instanceAdmin->teams()->attach($root, ['role' => 'admin']);
        $f->granted = User::factory()->create(['name' => 'Granted', 'email' => 'granted@example.com']);
        $write = ['read', 'write', 'deploy', 'delete'];
        $f->granted->teams()->attach($f->team, ['role' => 'member', 'access' => json_encode([['scope' => 'project', 'uuid' => $f->project->uuid, 'levels' => $write]])]);

        $project = [['scope' => 'project', 'uuid' => $f->project->uuid]];
        $f->tokens = ['anonymous' => null];
        foreach ([
            'read' => [$f->user, ['read'], $f->team],
            'write' => [$f->user, ['write'], $f->team],
            'deploy' => [$f->user, ['deploy'], $f->team],
            'root' => [$f->user, ['root'], $f->team],
            'member' => [$f->member, $write, $f->team],
            'granted' => [$f->granted, $write, $f->team, $project],
            'foreign' => [$f->other->user, ['root'], $f->other->team],
            'instance' => [$f->instanceAdmin, ['root'], $root],
            'scoped' => [$f->user, $write, $f->team, $project],
            'scopedResource' => [$f->user, $write, $f->team, [['scope' => 'resource', 'uuid' => $f->application->uuid]]],
            'scopedElsewhere' => [$f->user, $write, $f->team, [['scope' => 'project', 'uuid' => $f->elsewhere->uuid]]],
        ] as $role => $token) {
            [$user, $abilities, $team, $scopes] = $token + [3 => null];
            $token = $user->createToken($role, $abilities, teamId: $team->id);
            if ($scopes !== null) {
                $token->accessToken->update(['scopes' => $scopes]);
            }
            $f->tokens[$role] = $token->plainTextToken;
        }

        return $f;
    }

    /**
     * Another standalone database next to $f->database. $kind is a key of DATABASES.
     *
     * @param  array<string, mixed>  $attributes
     */
    public static function database(object $f, string $kind, array $attributes = []): Model
    {
        [$class, $secrets] = self::DATABASES[$kind];

        $database = $class::forceCreate($attributes + $secrets + $f->location + ['uuid' => "$f->name-$kind", 'name' => "$f->name $kind", 'status' => 'exited']);
        if ($kind === 'redis') {
            $database->environment_variables()->create(['key' => 'REDIS_USERNAME', 'value' => 'default']);
            $database->environment_variables()->create(['key' => 'REDIS_PASSWORD', 'value' => 'store-secret']);
        }

        return $database;
    }

    /**
     * @return list<string>
     */
    public static function databaseKinds(): array
    {
        return array_keys(self::DATABASES);
    }

    private static function team(string $name): object
    {
        $f = (object) ['name' => $name];
        $f->team = Team::factory()->create(['name' => ucfirst($name), 'description' => null]);
        $f->user = User::factory()->create(['name' => ucfirst($name), 'email' => "$name@example.com"]);
        $f->user->teams()->attach($f->team, ['role' => 'admin']);
        $f->member = User::factory()->create(['name' => 'Member', 'email' => "$name-member@example.com"]);
        $f->member->teams()->attach($f->team, ['role' => 'member']);
        $f->project = Project::factory()->create(['uuid' => "$name-project", 'team_id' => $f->team->id, 'name' => ucfirst($name)]);
        $f->environment = $f->project->environments()->sole();
        $f->environment->forceFill(['uuid' => "$name-environment"])->save();
        $f->server = Server::factory()->create(['uuid' => "$name-server", 'team_id' => $f->team->id, 'name' => "$name server", 'ip' => $name === 'store' ? '10.0.0.1' : '10.0.0.2']);
        $f->server->settings->update(['is_reachable' => true, 'is_usable' => true]);
        $f->destination = $f->server->standaloneDockers()->firstOrFail();
        $f->destination->forceFill(['uuid' => "$name-destination"])->save();
        $f->location = [
            'environment_id' => $f->environment->id,
            'destination_id' => $f->destination->id,
            'destination_type' => $f->destination->getMorphClass(),
        ];
        $f->application = Application::factory()->create($f->location + ['uuid' => "$name-application", 'name' => "$name application"]);
        $f->service = Service::factory()->create($f->location + ['uuid' => "$name-service", 'name' => "$name service", 'server_id' => $f->server->id]);
        $f->database = self::database($f, 'postgresql', ['uuid' => "$name-database"]);
        $f->tag = Tag::create(['name' => "$name-tag", 'team_id' => $f->team->id]);
        $f->tag->forceFill(['uuid' => "$name-tag"])->save();

        return $f;
    }
}
