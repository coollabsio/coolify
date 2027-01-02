<?php

use App\Models\Application;
use App\Models\InstanceSettings;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\StandalonePostgresql;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

const LARAVEL_GO_WEB_PASSWORD = 'correct horse battery';
const LARAVEL_GO_WEB_SECRET = 'JBSWY3DPEHPK3PXPJBSWY3DPEHPK3PXP';

// Constants that several page files use.
const WEB_APP = '/project/project-shop/environment/env-production/application/app-shop';
const WEB_SERVICE = '/project/project-shop/environment/env-production/service/service-shop';
const WEB_DATABASE = '/project/project-shop/environment/env-staging/database/postgres-shop';
const WEB_ACCESS = ['owner', 'member', 'granted', 'root', 'undecided'];
const DATA_PATHS = [
    'application' => '/project/project-shop/environment/env-production/application/app-shop',
    'service' => '/project/project-shop/environment/env-production/service/service-shop',
    'database' => '/project/project-shop/environment/env-staging/database/postgres-shop',
];
/** The resources and their models. */
const DATA_MODELS = [
    'application' => ['applications', 'app-shop', 'App\Models\Application'],
    'service' => ['services', 'service-shop', 'App\Models\Service'],
    'database' => ['standalone_postgresqls', 'postgres-shop', 'App\Models\StandalonePostgresql'],
];
const DATA_JSON = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest'];
const DATA_STAMPS = ['created_at' => '2026-01-01', 'updated_at' => '2026-01-01'];
const LARAVEL_GO_WEB_ACCESS = ['root', 'owner', 'member', 'granted', 'guarded', 'undecided'];
const WEB_PREVIEW_FILE = "services:\n  web:\n    image: nginx\n    expose:\n      - 3000\n  api_v2:\n    image: ghcr.io/shop/api\n    ports:\n      - '9000:8080'\n  db:\n    image: postgres:16\n";

/**
 * One instance with every kind of account that the web middleware treats in its own way.
 *
 * @return array<string, mixed>
 */
function laravelGoWebFixtures(): array
{
    InstanceSettings::forceCreate(['id' => 0, 'instance_name' => null]);
    // The first account owns the root team and creates localhost records.
    $user = function (string $name, array $attributes = []): User {
        $user = User::factory()->create(['name' => $name, 'email' => "$name@coolify.test", 'password' => bcrypt(LARAVEL_GO_WEB_PASSWORD), 'remember_token' => null, ...$attributes]);
        if ($user->id !== 0) {
            $personal = $user->teams()->sole();
            $user->teams()->detach();
            $personal->delete();
        }

        return $user->refresh();
    };
    $team = fn (string $name, array $attributes = []): Team => Team::factory()->create(['name' => $name, 'show_boarding' => false, 'personal_team' => false, ...$attributes]);

    $admin = $user('root', ['id' => 0]);
    Team::find(0)->update(['show_boarding' => false]);
    $bakery = $team('Bakery');
    $garage = $team('Garage');
    $strict = $team('Strict', ['is_two_factor_required' => true]);
    $new = $team('New', ['show_boarding' => true]);

    $users = [
        'root' => $admin,
        'owner' => $user('owner'),
        'member' => $user('member'),
        'granted' => $user('granted'),
        'undecided' => $user('undecided'),
        'guarded' => $user('guarded'),
        'forced' => $user('forced', ['force_password_reset' => true]),
        'strict' => $user('strict'),
        'new' => $user('new'),
        'sso' => $user('sso', ['password' => null]),
    ];
    $users['guarded']->forceFill([
        'two_factor_secret' => encrypt(LARAVEL_GO_WEB_SECRET),
        'two_factor_recovery_codes' => encrypt(json_encode(['recovery-one-1', 'recovery-two-2'])),
        'two_factor_confirmed_at' => now(),
    ])->save();

    $shop = Project::factory()->create(['uuid' => 'project-shop', 'team_id' => $bakery->id, 'name' => 'Bookshop & "Café"', 'description' => "Line one\nLine <two>", 'created_at' => '2026-03-04 05:06:07']);
    $shop->environments()->first()->update(['uuid' => 'env-production']);
    foreach (['staging' => 'Staging', 'release-10' => 'Release 10', 'release-2' => 'release 2', 'development' => 'development'] as $uuid => $name) {
        $shop->environments()->create(['uuid' => "env-$uuid", 'name' => $name, 'description' => "About $name"]);
    }
    $blog = Project::factory()->create(['uuid' => 'project-blog', 'team_id' => $bakery->id, 'name' => 'blog', 'icon_path' => 'icons/blog.png', 'updated_at' => '2026-05-05 05:05:05']);
    $blog->environments()->first()->update(['uuid' => 'env-blog']);
    Project::factory()->create(['uuid' => 'project-empty', 'team_id' => $bakery->id, 'name' => 'Archive'])->environments()->delete();
    $cars = Project::factory()->create(['uuid' => 'project-cars', 'team_id' => $garage->id, 'name' => 'Cars']);
    $cars->environments()->first()->update(['uuid' => 'env-cars']);

    $server = fn (string $name, Team $owner): Server => Server::factory()->create(['name' => $name, 'team_id' => $owner->id]);
    [$ten, $two, $hidden, $foreign] = [$server('Node 10', $bakery), $server('node 2', $bakery), $server('Internal', $bakery), $server('Foreign', $garage)];
    $destination = fn (Server $server): array => ['destination_type' => $server->standaloneDockers()->sole()->getMorphClass(), 'destination_id' => $server->standaloneDockers()->sole()->id];
    $production = $shop->environments()->where('uuid', 'env-production')->sole();
    $app = Application::factory()->create(['uuid' => 'app-shop', 'environment_id' => $production->id, ...$destination($ten)]);
    $app->additional_servers()->attach($two->id, ['standalone_docker_id' => $two->standaloneDockers()->sole()->id]);
    Service::factory()->create(['uuid' => 'service-shop', 'environment_id' => $production->id, 'server_id' => $hidden->id, ...$destination($hidden)]);
    Service::factory()->create(['uuid' => 'service-blog', 'environment_id' => $blog->environments()->sole()->id, 'server_id' => $foreign->id, ...$destination($foreign)]);
    StandalonePostgresql::create(['name' => 'Shop data', 'postgres_password' => 'secret', 'uuid' => 'postgres-shop', 'environment_id' => $shop->environments()->where('uuid', 'env-staging')->value('id'), ...$destination($ten)]);

    $join = fn (string $name, Team $team, string $role = 'owner', ?array $access = null) => $users[$name]->teams()->attach($team, ['role' => $role, 'access' => $access === null ? null : json_encode($access)]);
    $grant = fn (string $scope, string $uuid, string ...$levels): array => ['scope' => $scope, 'uuid' => $uuid, 'levels' => $levels];
    $join('owner', $bakery);
    $join('owner', $garage, 'admin');
    $users['owner']->forceFill(['current_team_id' => $bakery->id, 'starred_menu_items' => ['server' => ['proxy', '<b>']]])->save();
    $join('member', $bakery, 'member');
    $join('granted', $bakery, 'member', [$grant('resource', 'app-shop', 'read'), $grant('environment', 'env-staging', 'write'), $grant('project', 'project-cars', 'root')]);
    $join('undecided', $bakery);
    $join('undecided', $garage, 'member');
    $join('guarded', $bakery, 'admin');
    $join('forced', $bakery);
    $join('strict', $strict);
    $join('new', $new);
    $join('sso', $bakery, 'admin');
    DB::table('oauth_identities')->insert(['user_id' => $users['sso']->id, 'provider' => 'github', 'issuer' => 'github', 'provider_user_id' => '1', 'created_at' => now(), 'updated_at' => now()]);

    // Older than each request, so that a write of updated_at is visible.
    DB::table('users')->update(['updated_at' => '2026-02-01 00:00:00']);
    // The first case can write it in the second of the creation, and then only the second runtime shows a change.
    DB::table('applications')->update(['updated_at' => '2026-02-01 00:00:00']);

    return ['users' => array_map(fn (User $user): int => $user->id, $users), 'teams' => ['bakery' => $bakery->id, 'garage' => $garage->id, 'strict' => $strict->id, 'new' => $new->id]];
}
