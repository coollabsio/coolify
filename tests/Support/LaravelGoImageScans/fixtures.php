<?php

/*
 * One team with every kind of scanned resource, for the scan_*.php files of the live jobs. The resources are on server 1,
 * which connects as a non-root user, except the ones that say otherwise.
 */

use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\Environment;
use App\Models\EnvironmentVariable;
use App\Models\ImageSbom;
use App\Models\ImageScan;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Team;
use App\Models\User;
use Illuminate\Support\Facades\DB;

$model = fn (string $class, int $id): array => ['model' => $class, 'id' => $id];
$image = fn (string $name): string => 'sha256:'.hash('sha256', $name);
$finding = fn (string $id, array $more = []): array => [
    'id' => $id, 'aliases' => [], 'severity' => 'high', 'package' => 'openssl', 'version' => '3.0.1', 'type' => 'deb', 'artifactId' => 'a1',
    'fixedIn' => '3.0.2', 'fixState' => 'fixed', 'kev' => false, 'epss' => 0.01, 'risk' => 5.5, 'summary' => 'A flaw', 'layer' => 'app',
    'cvssScore' => 7.5, 'title' => 'A flaw in the parser of '.$id, 'displayId' => $id, 'namespace' => 'debian:distro:debian:13', 'matchType' => 'exact-direct-match', ...$more,
];
$exploited = fn (string $id, array $more = []): array => $finding($id, ['kev' => true, 'severity' => 'critical', 'cvssScore' => 9.8, ...$more]);
$entry = fn (string $ref, string $kind, array $fixed, array $more = []): array => ['ref' => $ref, 'digest' => 'sha256:'.str_repeat('c', 64), 'kind' => $kind, 'better' => true, 'fixed_ids' => $fixed,
    'fixes' => ['critical' => 0, 'high' => count($fixed), 'medium' => 0], 'added' => 0, 'left' => ['critical' => 0, 'high' => 0, 'medium' => 0], 'eol' => null, 'scanned_at' => '2026-03-04T01:00:00+00:00', ...$more];
$candidates = fn (string $status, array $entries = [], array $more = []): array => ['status' => $status, 'checked_at' => '2026-03-04T05:00:00+00:00', 'error' => null, 'tags_truncated' => false, 'entries' => $entries, ...$more];

// Saves a completed scan as ScanImage does, without its stored status.
$scan = fn (string $class, int $id, string $ref, array $findings, array $more = []): ImageScan => ImageScan::query()->forceCreate([
    'uuid' => "scan-$class-$id-".substr(md5($ref), 0, 6), 'server_id' => 1, 'image_id' => $image($ref), 'resource_type' => "App\\Models\\$class", 'resource_id' => $id, 'image_ref' => $ref, 'status' => 'completed', 'builds_image' => false,
    'is_baseline' => false, 'summary' => ['ignored' => 0, 'eol_distro' => null, 'truncated' => false], 'findings' => $findings,
    'grype_db_built_at' => '2026-03-03 06:30:00', 'scanned_at' => '2026-03-04 04:50:00', 'created_at' => '2026-03-04 04:50:00', ...$more,
]);
$sbom = fn (string $imageId, array $more = []): ImageSbom => ImageSbom::query()->forceCreate(['server_id' => 1, 'image_id' => $imageId, 'platform' => 'linux/amd64', 'packages' => [], 'packages_truncated' => false, 'last_used_at' => '2026-02-01 00:00:00', ...$more]);
$ignore = fn (array $values): bool => DB::table('image_scan_ignores')->insert(['uuid' => 'ignore-'.md5(serialize($values)), 'team_id' => 30, 'reason' => 'Not used', 'created_at' => '2026-02-20 00:00:00', 'updated_at' => '2026-02-20 00:00:00', ...$values]);
$policy = fn (?string $scope, ?int $id, array $values): int => DB::table('image_scan_policies')->updateOrInsert(['scope_type' => $scope === null ? null : "App\\Models\\$scope", 'scope_id' => $id], ['uuid' => "policy-$scope-$id", ...$values]) ? 1 : 0;

$seed = function (): void {
    InstanceSettings::forceCreate(['id' => 0, 'fqdn' => 'https://coolify.example.com']);
    Team::factory()->create(['id' => 0]);
    foreach ([30, 31] as $id) {
        Team::factory()->create(['id' => $id, 'name' => "Team $id"]);
    }
    User::factory()->create(['id' => 1, 'email' => 'owner@example.com'])->teams()->attach(30, ['role' => 'owner']);
    $key = PrivateKey::factory()->create(['team_id' => 30]);
    foreach ([0 => ['root', 0], 1 => ['deploy', 30], 2 => ['root', 30], 3 => ['root', 30], 9 => ['root', 31]] as $id => [$user, $team]) {
        Server::factory()->create(['id' => $id, 'uuid' => "server-$id", 'name' => "server-$id", 'team_id' => $team, 'user' => $user, 'ip' => "192.0.2.1$id", 'private_key_id' => $key->id]);
        StandaloneDocker::query()->where('server_id', $id)->delete();
        DB::table('standalone_dockers')->insert(['id' => $id, 'uuid' => "destination-$id", 'name' => 'coolify', 'network' => 'coolify', 'server_id' => $id, 'created_at' => now(), 'updated_at' => now()]);
    }
    DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'force_disabled' => false, 'is_image_scan_enabled' => true, 'image_rescan_days' => 1]);
    DB::table('server_settings')->where('server_id', 2)->update(['is_image_scan_enabled' => false]);

    $place = [];
    foreach ([1 => 30, 2 => 31] as $id => $team) {
        $project = Project::factory()->create(['id' => $id, 'uuid' => "project-$id", 'name' => "Project $id", 'team_id' => $team]);
        Environment::query()->where('project_id', $project->id)->delete();
        DB::table('environments')->insert(['id' => $id, 'uuid' => "environment-$id", 'name' => 'production', 'project_id' => $project->id, 'created_at' => now(), 'updated_at' => now()]);
        $place[$team] = ['environment_id' => $id, 'destination_type' => StandaloneDocker::class, 'destination_id' => $team === 30 ? 1 : 9];
    }
    $app = fn (int $id, string $name, string $pack, array $more = []) => Application::factory()->create(['id' => $id, 'uuid' => "application-$id", 'name' => $name, 'build_pack' => $pack, 'git_repository' => 'acme/shop', ...$place[30], ...$more]);
    $app(1, 'shop', 'dockerimage', ['docker_registry_image_name' => 'acme/shop', 'docker_registry_image_tag' => '1.4.1']);
    $app(2, 'api', 'dockerfile');
    $app(3, 'stack', 'dockercompose', ['compose_parsing_version' => '5', 'docker_compose_raw' => "services:\n  web:\n    build: .\n    image: acme/web\n  cache:\n    image: 'redis:\${REDIS_TAG:-7.2}'\n  db:\n    image: postgres:17.2\n"]);
    $app(4, 'site', 'nixpacks');
    $app(5, 'quiet', 'dockerimage', ['docker_registry_image_name' => 'acme/quiet', 'docker_registry_image_tag' => '1.0.0']);
    $app(6, 'elsewhere', 'dockerimage', ['docker_registry_image_name' => 'acme/shop', 'docker_registry_image_tag' => '1.4.1', 'destination_id' => 2]);
    $app(7, 'foreign', 'dockerimage', ['docker_registry_image_name' => 'acme/shop', 'docker_registry_image_tag' => '1.4.1', ...$place[31]]);
    DB::table('application_settings')->update(['is_image_scan_enabled' => true]);
    DB::table('application_settings')->where('application_id', 5)->update(['is_image_scan_enabled' => false]);
    foreach ([1 => [1, 'finished', 0, 'HEAD'], 2 => [2, 'finished', 0, str_repeat('a', 40)], 3 => [3, 'finished', 0, 'HEAD'], 4 => [4, 'finished', 0, str_repeat('b', 40)], 5 => [2, 'finished', 12, str_repeat('d', 40)], 6 => [2, 'failed', 0, str_repeat('e', 40)]] as $id => [$application, $status, $pull, $commit]) {
        ApplicationDeploymentQueue::withoutEvents(fn () => ApplicationDeploymentQueue::forceCreate(['id' => $id, 'application_id' => (string) $application, 'deployment_uuid' => "deployment-$id", 'status' => $status, 'pull_request_id' => $pull, 'commit' => $commit, 'server_id' => 1, 'destination_id' => '1']));
    }

    Service::factory()->create(['id' => 1, 'uuid' => 'service-1', 'name' => 'automation', 'server_id' => 1, ...$place[30]]);
    foreach ([1 => ['n8n', 'n8nio/n8n:${N8N_VERSION:-1.2.0}', false], 2 => ['runner', 'n8nio/runners:1.2.0', false], 3 => ['init', 'alpine:3.20', true]] as $id => [$name, $ref, $excluded]) {
        ServiceApplication::forceCreate(['id' => $id, 'uuid' => "service-application-$id", 'name' => $name, 'human_name' => $id === 1 ? 'Workflow *editor*' : null, 'service_id' => 1, 'image' => $ref, 'exclude_from_status' => $excluded]);
    }
    ServiceDatabase::forceCreate(['id' => 1, 'uuid' => 'service-database-1', 'name' => 'postgresql', 'service_id' => 1, 'image' => 'postgres:17.2']);
    EnvironmentVariable::forceCreate(['id' => 900, 'uuid' => 'variable-900', 'key' => 'N8N_VERSION', 'value' => '1.3.0', 'is_preview' => false, 'resourceable_type' => Service::class, 'resourceable_id' => 1]);
    StandalonePostgresql::forceCreate(['postgres_password' => 'secret', 'id' => 1, 'uuid' => 'postgres-1', 'name' => 'orders', 'image' => 'postgres:17.2', ...$place[30]]);
    StandaloneRedis::forceCreate(['id' => 1, 'uuid' => 'redis-1', 'name' => 'cache', 'image' => 'registry.example.com:5000/acme/redis:7.2.4', ...$place[30]]);
};

return compact('model', 'image', 'finding', 'exploited', 'entry', 'candidates', 'scan', 'sbom', 'ignore', 'policy', 'seed');
