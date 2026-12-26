<?php

use App\Helpers\SslHelper;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\Tag;
use Illuminate\Support\Facades\DB;

const RESOURCE_APP = '/project/project-shop/environment/env-production/application/app-shop';
const RESOURCE_SERVICE = '/project/project-shop/environment/env-production/service/service-shop';
const RESOURCE_DATABASE = '/project/project-shop/environment/env-staging/database/postgres-shop';
const RESOURCE_JSON = ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest'];

function resourcePost(LaravelGoWebBrowser $browser, string $path, array $body = [], string $method = 'POST'): object
{
    $reply = $browser->send($method, $path, $body, [...RESOURCE_JSON, 'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);

    return (object) ['status' => $reply->status, 'body' => json_decode($reply->body)];
}

/** An intended difference: PHP also lists the tags of resources that the user cannot see. $visible gives each tag to an application that a user with grants sees. The access test checks the other tags. */
function resourceTags(bool $visible = false): void
{
    $team = DB::table('projects')->where('uuid', 'project-shop')->value('team_id');
    foreach (['shop', 'blue', 'a <b>'] as $name) {
        Tag::create(['name' => $name, 'team_id' => $team]);
    }
    foreach ([Application::firstWhere('uuid', 'app-shop'), Service::firstWhere('uuid', 'service-shop'), StandalonePostgresql::firstWhere('uuid', 'postgres-shop')] as $resource) {
        $resource->tags()->attach(Tag::firstWhere('name', 'shop'));
    }
    if ($visible) {
        Application::firstWhere('uuid', 'app-shop')->tags()->attach(Tag::where('name', '!=', 'shop')->pluck('id'));
    }
}

describe('resource page frame', function () {
    it('has the same props for each access', function (string $user, string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $path) {
            resourceTags($user === 'granted');
            $browser->login($user);
            $browser->get("$path?ui=svelte");
            $browser->visit($path);
        });
    })->with(['owner', 'member', 'granted', 'root', 'undecided', 'guarded'])->with([RESOURCE_APP.'/tags', RESOURCE_SERVICE.'/tags', RESOURCE_DATABASE.'/tags']);
});

/** Rows for a state of a resource. */
function resourceState(string $table, string $uuid, array $values): void
{
    DB::table($table)->where('uuid', $uuid)->update($values);
}

function resourceSettings(array $values): void
{
    DB::table('application_settings')->where('application_id', Application::firstWhere('uuid', 'app-shop')->id)->update($values);
}

function resourceWithoutExtraServer(): void
{
    DB::table('additional_destinations')->delete();
}

/** Every server gets a key, so that the SSH commands run. */
function resourceKey(): void
{
    static $pair;
    $pair ??= PrivateKey::generateNewKeyPair('ed25519');
    DB::table('private_keys')->insertOrIgnore(['id' => 1, 'uuid' => 'server-key', 'name' => 'Servers', 'private_key' => encrypt($pair['private_key'], false),
        'team_id' => DB::table('projects')->where('uuid', 'project-shop')->value('team_id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->update(['private_key_id' => 1]);
}

/** Both runs start a stop at another second. */
function resourceStopClock(LaravelGoWebBrowser $browser): void
{
    array_walk_recursive($browser->log, $clock = function (mixed $value) use (&$clock): void {
        if (! is_object($value)) {
            return;
        }
        if (isset($value->startedAt, $value->secondsLeft) && abs(time() - $value->startedAt) < 60) {
            $value->startedAt = 'now';
            $value->secondsLeft = $value->timeout - $value->secondsLeft < 5 ? 'all' : $value->secondsLeft;
        }
        $fields = get_object_vars($value);
        array_walk_recursive($fields, $clock);
    });
}

/** @param list<array{0: string, 1?: array<string, mixed>, 2?: string}> $requests */
function resourceRequests(LaravelGoWebBrowser $browser, string $user, string $page, array $requests): array
{
    $browser->random(['deployment_uuid', 'redirect'])->login($user);
    $browser->visit($page);

    $replies = array_map(fn (array $request): object => resourcePost($browser, ...$request), $requests);
    resourceStopClock($browser);

    return $replies;
}

describe('resource states', function () {
    it('shows an application', function (Closure $prepare) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($prepare) {
            $prepare();
            foreach (['owner', 'member'] as $user) {
                $browser->cookies = [];
                $browser->login($user);
                $browser->visit(RESOURCE_APP.'/tags');
            }
        });
    })->with([
        'one server' => [fn () => resourceWithoutExtraServer()],
        'dockerfile' => [fn () => resourceState('applications', 'app-shop', ['build_pack' => 'dockerfile', 'fqdn' => 'https://shop.test,http://shop.test:3000/path', 'ports_mappings' => '8080:80'])],
        'compose' => [fn () => resourceState('applications', 'app-shop', ['build_pack' => 'dockercompose', 'docker_compose_domains' => '{"web":{"domain":"https://web.test:8080"}}'])],
        'loaded compose' => [fn () => resourceState('applications', 'app-shop', ['build_pack' => 'dockercompose', 'docker_compose_raw' => "services:\n  web:\n    image: nginx\n", 'docker_compose' => "services:\n  web:\n    image: nginx\n"])],
        'docker image' => [fn () => resourceState('applications', 'app-shop', ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx', 'docker_registry_image_tag' => 'latest'])],
        'nixpacks and running' => [fn () => resourceState('applications', 'app-shop', ['build_pack' => 'nixpacks', 'status' => 'running:healthy'])],
        'restart limit' => [function () {
            resourceWithoutExtraServer();
            resourceState('applications', 'app-shop', ['status' => 'exited:unhealthy', 'container_present' => true, 'restart_limit_reached' => true, 'restart_count' => 12, 'max_restart_count' => 10]);
        }],
        'replicas' => [function () {
            resourceWithoutExtraServer();
            resourceState('applications', 'app-shop', ['replicas' => 3, 'ports_mappings' => null]);
        }],
        'a deployment' => [fn () => DB::table('application_deployment_queues')->insert(['application_id' => (string) Application::firstWhere('uuid', 'app-shop')->id, 'deployment_uuid' => 'deployment-one', 'status' => 'in_progress', 'pull_request_id' => 0, 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01'])],
        'swarm' => [function () {
            resourceWithoutExtraServer();
            DB::table('server_settings')->where('server_id', Application::firstWhere('uuid', 'app-shop')->destination->server_id)->update(['is_swarm_manager' => true]);
        }],
        'unreachable' => [fn () => DB::table('server_settings')->update(['is_reachable' => false])],
        'archive source' => [fn () => resourceState('applications', 'app-shop', ['is_archive_source' => true])],
    ]);

    it('redirects or refuses a wrong address', function (string $path) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($path) {
            $browser->login();
            $browser->visit($path);
        });
    })->with([
        '/project/none/environment/env-production/application/app-shop/tags', '/project/project-shop/environment/none/application/app-shop/tags',
        '/project/project-shop/environment/env-staging/application/app-shop/tags', '/project/project-shop/environment/env-staging/database/none/tags',
        '/project/project-shop/environment/env-staging/service/none/tags', '/project/project-blog/environment/env-blog/service/service-blog/tags',
    ]);

    it('sends a guest to the login', function () {
        inBothRuntimes(fn (LaravelGoWebBrowser $browser) => $browser->visit(RESOURCE_APP.'/tags'));
    });
});

describe('resource heading', function () {
    it('answers the status, the check and the star', function (string $user, string $type, string $uuid, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $page) {
            $browser->login($user);
            $browser->visit("$page/tags");
            $browser->get("/resources/layout/$type/$uuid/status", RESOURCE_JSON);
            foreach (['check', 'star', 'star', 'actions/checked', 'actions/reopen', 'actions/restart-plan', 'actions/none'] as $action) {
                resourcePost($browser, "/resources/layout/$type/$uuid/$action");
            }
            $browser->get("/resources/layout/$type/none/status", RESOURCE_JSON);
        });
    })->with(['owner', 'member', 'granted', 'root'])->with([
        ['application', 'app-shop', RESOURCE_APP], ['service', 'service-shop', RESOURCE_SERVICE], ['database', 'postgres-shop', RESOURCE_DATABASE],
    ]);

    it('deploys, restarts and stops an application', function (string $user, string $action, array $body = [], array $state = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $body, $state) {
            resourceState('applications', 'app-shop', ['docker_registry_image_name' => 'shop/web', ...$state]);
            resourceRequests($browser, $user, RESOURCE_APP.'/tags', [["/resources/layout/application/app-shop/actions/$action", $body], ["/resources/layout/application/app-shop/actions/$action", $body]]);
        });
    })->with([
        ['owner', 'deploy'], ['owner', 'deploy', ['force_rebuild' => true]], ['owner', 'force-deploy-without-cache'], ['owner', 'restart'], ['owner', 'stop'],
        ['owner', 'stop', ['docker_cleanup' => false]], ['member', 'deploy'], ['granted', 'stop'], ['member', 'restart'],
        ['owner', 'deploy', [], ['docker_registry_image_name' => null]], ['owner', 'restart', [], ['docker_registry_image_name' => null]],
        ['owner', 'deploy', [], ['build_pack' => 'dockercompose']],
    ]);

    it('stops a database or a service', function (string $user, string $type, string $uuid, string $page, array $body) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $page, $body) {
            resourceRequests($browser, $user, "$page/tags", [["/resources/layout/$type/$uuid/actions/stop", $body]]);
        });
    })->with(['owner', 'member'])->with([
        ['service', 'service-shop', RESOURCE_SERVICE, []], ['service', 'service-shop', RESOURCE_SERVICE, ['docker_cleanup' => false]],
        ['database', 'postgres-shop', RESOURCE_DATABASE, []], ['database', 'postgres-shop', RESOURCE_DATABASE, ['docker_cleanup' => false]],
    ]);

    it('starts and restarts a service', function (string $action) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($action) {
            resourceKey();
            $browser->random(['activityId'], false);
            resourceRequests($browser, 'owner', RESOURCE_SERVICE.'/tags', [["/resources/layout/service/service-shop/actions/$action"]]);
        });
    })->with(['start', 'restart', 'pull-and-restart', 'force-deploy']);
});

describe('resource sections', function () {
    it('changes the tags', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            resourceTags($user === 'granted');
            $browser->login($user);
            $browser->visit("$page/tags");
            [$shop, $blue] = [Tag::firstWhere('name', 'shop')->id, Tag::firstWhere('name', 'blue')->id];
            foreach ([['newTags' => 'New one shop x'], ['newTags' => 'a'], [], ['newTags' => ['x']], ['newTags' => '<b>bold</b> new']] as $body) {
                resourcePost($browser, "$page/tags", $body);
            }
            foreach ([['id' => $blue], ['id' => $shop], ['id' => 99999], ['id' => 'x'], []] as $body) {
                resourcePost($browser, "$page/tags/attach", $body);
            }
            foreach ([['id' => $shop], ['id' => 99999], []] as $body) {
                resourcePost($browser, "$page/tags/detach", $body);
            }
            $browser->visit("$page/tags");
        });
    })->with(['owner', 'member', 'granted'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE]);

    it('changes the resource limits', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            $browser->login($user);
            $browser->visit("$page/resource-limits");
            foreach ([
                ['limitsCpus' => '1.5', 'limitsCpuset' => '0-2', 'limitsCpuShares' => 512, 'limitsMemory' => '512m', 'limitsMemorySwap' => '1g', 'limitsMemorySwappiness' => 30, 'limitsMemoryReservation' => '256m'],
                [], ['limitsMemory' => 'x', 'limitsCpus' => 'many', 'limitsMemorySwappiness' => 200], ['limitsCpuset' => ['a'], 'limitsCpuShares' => 'x'],
            ] as $body) {
                resourcePost($browser, "$page/resource-limits", $body);
            }
            $browser->visit("$page/resource-limits");
        });
    })->with(['owner', 'member', 'granted'])->with([RESOURCE_APP, RESOURCE_DATABASE]);

    it('changes the Swarm settings', function (string $user, bool $swarm) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $swarm) {
            resourceWithoutExtraServer();
            DB::table('server_settings')->where('server_id', Application::firstWhere('uuid', 'app-shop')->destination->server_id)->update(['is_swarm_manager' => $swarm]);
            $browser->login($user);
            $browser->visit(RESOURCE_APP.'/swarm');
            foreach ([
                ['swarmReplicas' => 3, 'swarmPlacementConstraints' => 'node.role == worker', 'isSwarmOnlyWorkerNodes' => false], ['swarmReplicas' => 'x', 'isSwarmOnlyWorkerNodes' => 'x'], [],
                ['swarmReplicas' => 1, 'swarmPlacementConstraints' => '', 'isSwarmOnlyWorkerNodes' => true],
            ] as $body) {
                resourcePost($browser, RESOURCE_APP.'/swarm', $body);
            }
            $browser->visit(RESOURCE_APP.'/swarm');
        });
    })->with([['owner', true], ['owner', false], ['member', true]]);

    it('deletes a resource', function (string $user, string $page, array $body) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page, $body) {
            $browser->login($user);
            $browser->visit("$page/danger");
            resourcePost($browser, "$page/danger/flush", $body);
            resourcePost($browser, "$page/danger/delete", $body);
            $browser->visit("$page/danger");
        });
    })->with(['owner', 'member', 'granted'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE])->with([
        'all' => [['selectedActions' => ['delete_volumes', 'docker_cleanup'], 'password' => LARAVEL_GO_WEB_PASSWORD]],
        'wrong password' => [['selectedActions' => [], 'password' => 'wrong']], 'no actions' => [['password' => LARAVEL_GO_WEB_PASSWORD]],
    ]);

    it('flushes a database', function (string $class, array $replies) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($class, $replies) {
            $database = StandalonePostgresql::firstWhere('uuid', 'postgres-shop');
            resourceKey();
            $secret = [StandaloneKeydb::class => ['keydb_password' => 'secret'], StandaloneDragonfly::class => ['dragonfly_password' => 'secret']][$class] ?? [];
            $class::forceCreate([...$secret, 'name' => 'Cache', 'uuid' => 'cache-shop', 'environment_id' => $database->environment_id, 'destination_type' => $database->destination_type, 'destination_id' => $database->destination_id]);
            $browser->login();
            $page = str_replace('postgres-shop', 'cache-shop', RESOURCE_DATABASE);
            $browser->visit("$page/danger");
            $browser->outside([['match' => 'FLUSHALL', ...$replies]]);
            resourcePost($browser, "$page/danger/flush", ['password' => LARAVEL_GO_WEB_PASSWORD]);
        });
    })->with([StandaloneRedis::class, StandaloneKeydb::class, StandaloneDragonfly::class])->with([
        'flushed' => [['stdout' => 'OK']], 'refused' => [['stdout' => 'NOAUTH <b>']], 'failed' => [['stderr' => 'no container', 'exit_code' => 1]],
    ]);
});

describe('resource health checks', function () {
    it('changes the health check of an application', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            resourceState('applications', 'app-shop', ['health_check_command' => 'curl secret', 'health_check_response_text' => 'secret']);
            $browser->login($user);
            $browser->visit(RESOURCE_APP.'/healthcheck');
            $form = [
                'healthCheckEnabled' => false, 'healthCheckType' => 'http', 'healthCheckCommand' => null, 'healthCheckMethod' => 'GET', 'healthCheckScheme' => 'http', 'healthCheckHost' => 'localhost',
                'healthCheckPort' => 8080, 'healthCheckPath' => '/up', 'healthCheckReturnCode' => 200, 'healthCheckResponseText' => 'fine', 'healthCheckInterval' => 7, 'healthCheckTimeout' => 5,
                'healthCheckRetries' => 3, 'healthCheckStartPeriod' => 2, 'customHealthcheckFound' => false,
            ];
            foreach (['', '/toggle'] as $path) {
                foreach ([[], ['healthCheckEnabled' => true, 'healthCheckPort' => '81'], ['healthCheckHost' => '[::1]'], ['healthCheckHost' => 'a b', 'healthCheckPath' => ';x y', 'healthCheckReturnCode' => 3], ['healthCheckType' => 'cmd', 'healthCheckCommand' => 'curl; x']] as $change) {
                    resourcePost($browser, RESOURCE_APP."/healthcheck$path", [...$form, ...$change]);
                }
                resourcePost($browser, RESOURCE_APP."/healthcheck$path");
            }
            $browser->visit(RESOURCE_APP.'/healthcheck');
        });
    })->with(['owner', 'member', 'granted']);

    it('changes the health check of a database', function (string $user, ?string $hash) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $hash) {
            resourceState('standalone_postgresqls', 'postgres-shop', ['config_hash' => $hash]);
            $browser->login($user);
            $browser->visit(RESOURCE_DATABASE.'/healthcheck');
            $form = ['healthCheckEnabled' => true, 'healthCheckInterval' => 20, 'healthCheckTimeout' => 6, 'healthCheckRetries' => 4, 'healthCheckStartPeriod' => 9];
            foreach (['', '/toggle'] as $path) {
                foreach ([$form, [...$form, 'healthCheckInterval' => 0, 'healthCheckRetries' => 'x'], []] as $body) {
                    resourcePost($browser, RESOURCE_DATABASE."/healthcheck$path", $body);
                }
            }
            $browser->visit(RESOURCE_DATABASE.'/healthcheck');
        });
    })->with([['owner', null], ['owner', 'old'], ['member', null], ['granted', null]]);
});

function resourceAdvancedForm(array $changes = []): array
{
    $switches = ['isGitSubmodulesEnabled', 'isGitLfsEnabled', 'isGitShallowCloneEnabled', 'isAutoDeployEnabled', 'isAutoCancelQueuedDeploymentsEnabled', 'isGzipEnabled', 'isStripprefixEnabled', 'injectBuildArgsToDockerfile', 'includeNetworkHostsInBuild', 'isForceHttpsEnabled'];
    $off = ['isAutoCancelBuildingDeploymentsEnabled', 'isLogDrainEnabled', 'isGpuEnabled', 'isBuildServerEnabled', 'isConsistentContainerNameEnabled', 'isRawComposeDeploymentEnabled', 'isConnectToDockerNetworkEnabled', 'disableBuildCache', 'includeSourceCommitInBuild'];

    return [...array_fill_keys($switches, true), ...array_fill_keys($off, false), 'gpuDriver' => 'nvidia', 'gpuCount' => null, 'gpuDeviceIds' => null, 'gpuOptions' => null, 'customInternalName' => null, 'customContainerNamePrefix' => null, 'stopGracePeriod' => '', 'maxRestartCount' => 10, ...$changes];
}

describe('resource advanced settings', function () {
    it('shows the settings', function (string $user, array $settings, array $metadata = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $settings, $metadata) {
            resourceSettings($settings ?: ['is_gpu_enabled' => false]);
            if ($metadata !== []) {
                DB::table('servers')->update(['server_metadata' => json_encode($metadata)]);
            }
            $browser->login($user);
            $browser->visit(RESOURCE_APP.'/advanced');
        });
    })->with([
        ['owner', []], ['member', []], ['granted', []], ['root', []],
        'custom values' => ['owner', ['traefik_certificate_resolver' => 'dns', 'stop_grace_period' => 90, 'rolling_update_drain_seconds' => 900, 'gpu_count' => 'all', 'custom_internal_name' => 'web', 'is_consistent_container_name_enabled' => true]],
        'gpus' => ['owner', ['traefik_certificate_resolver' => 'none'], ['collected_at' => '2026-01-01T00:00:00+00:00', 'nvidia_container_toolkit' => true, 'gpus' => [['index' => 0, 'uuid' => 'GPU-1', 'memory_mb' => 24564, 'name' => 'RTX'], ['index' => 1]]]],
        'no gpus' => ['owner', [], ['gpus' => []]],
    ]);

    it('saves', function (string $user, string $action, Closure $bodies) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $action, $bodies) {
            resourceState('applications', 'app-shop', ['fqdn' => 'http://shop.test']);
            $browser->login($user);
            $browser->visit(RESOURCE_APP.'/advanced');
            foreach ($bodies() as $body) {
                resourcePost($browser, RESOURCE_APP.'/advanced', ['action' => $action, ...$body]);
            }
            $browser->visit(RESOURCE_APP.'/advanced');
        });
    })->with([
        'switches' => ['owner', 'instantSave', fn () => [resourceAdvancedForm(), resourceAdvancedForm(['isGzipEnabled' => false, 'isAutoCancelBuildingDeploymentsEnabled' => true]), resourceAdvancedForm(['isLogDrainEnabled' => true, 'isGitLfsEnabled' => false]), resourceAdvancedForm(['isGpuEnabled' => 'x']), []]],
        'build server' => ['owner', 'instantSave', fn () => [resourceAdvancedForm(['isBuildServerEnabled' => true])]],
        'member' => ['member', 'instantSave', fn () => [resourceAdvancedForm()]],
        'gpu' => ['owner', 'submit', fn () => [resourceAdvancedForm(['gpuCount' => '2']), resourceAdvancedForm(['gpuCount' => 3]), resourceAdvancedForm(['gpuCount' => 'two']), resourceAdvancedForm(['gpuCount' => '1', 'gpuDeviceIds' => '0,1']), resourceAdvancedForm(['gpuDeviceIds' => '0', 'gpuOptions' => 'a=b']), resourceAdvancedForm(['gpuOptions' => 'wrong'])]],
        'custom name' => ['owner', 'saveCustomName', fn () => [resourceAdvancedForm(['customInternalName' => 'My Shop!']), resourceAdvancedForm(['customInternalName' => '']), resourceAdvancedForm(['customInternalName' => '!!']), resourceAdvancedForm(['customInternalName' => 'app-shop'])]],
        'prefix' => ['owner', 'saveCustomNamePrefix', fn () => [resourceAdvancedForm(['customContainerNamePrefix' => 'My Shop!']), resourceAdvancedForm(['customContainerNamePrefix' => str_repeat('long ', 10)]), resourceAdvancedForm(['customContainerNamePrefix' => ''])]],
        'resolver' => ['owner', 'saveCertificateResolver', fn () => [['certificateResolverMode' => 'custom', 'certificateResolverName' => 'dns'], ['certificateResolverMode' => 'custom', 'certificateResolverName' => 'none'], ['certificateResolverMode' => 'custom', 'certificateResolverName' => 'a b'], ['certificateResolverMode' => 'custom'], ['certificateResolverMode' => 'x'], [], ['certificateResolverMode' => 'none', 'certificateResolverName' => 'x y'], ['certificateResolverMode' => 'server']]],
        'grace period' => ['owner', 'saveStopGracePeriod', fn () => [['stopGracePeriod' => 60], ['stopGracePeriod' => '0'], ['stopGracePeriod' => 'x'], ['stopGracePeriod' => 9999], ['stopGracePeriod' => '']]],
        'drain' => ['owner', 'saveRollingUpdateDrainSeconds', fn () => [['rollingUpdateDrainSeconds' => 60], ['rollingUpdateDrainSeconds' => -1], ['rollingUpdateDrainSeconds' => 301], ['rollingUpdateDrainSeconds' => 'x'], []]],
        'restart limit' => ['owner', 'saveMaxRestartCount', fn () => [['maxRestartCount' => 3], ['maxRestartCount' => -1], []]],
        'unknown' => ['owner', 'nothing', fn () => [[]]],
        'member and unknown' => ['member', 'nothing', fn () => [[]]],
    ]);
});

describe('resource maintenance page', function () {
    it('changes the maintenance mode and its page', function (string $user, string $page, string $proxy, array $ssh = []) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page, $proxy, $ssh) {
            resourceKey();
            DB::table('servers')->update(['proxy' => json_encode(['type' => $proxy, 'status' => 'running'])]);
            DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
            $browser->outside($ssh);
            $browser->login($user);
            $browser->visit("$page/maintenance");
            resourcePost($browser, "$page/maintenance", ['maintenancePage' => '<h1>Later</h1>']);
            resourcePost($browser, "$page/maintenance/toggle");
            foreach ([['maintenancePage' => ''], ['maintenancePage' => str_repeat('a', 1024 * 1024 + 1)], []] as $body) {
                resourcePost($browser, "$page/maintenance", $body);
            }
            resourcePost($browser, "$page/maintenance/reset");
            resourcePost($browser, "$page/maintenance/toggle");
            $browser->visit("$page/maintenance");
        });
    })->with([
        ['owner', RESOURCE_APP, 'TRAEFIK'], ['owner', RESOURCE_SERVICE, 'TRAEFIK'], ['owner', RESOURCE_APP, 'CADDY'], ['owner', RESOURCE_APP, 'NONE'], ['member', RESOURCE_APP, 'TRAEFIK'], ['granted', RESOURCE_APP, 'TRAEFIK'],
        'failed command' => ['owner', RESOURCE_APP, 'TRAEFIK', [['match' => 'maintenance', 'stderr' => 'no <space>', 'exit_code' => 1]]],
    ]);
});

describe('resource charts', function () {
    it('shows the state of the metrics and the analytics', function (string $user, string $page, array $sections, Closure $prepare) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page, $sections, $prepare) {
            $prepare();
            $browser->login($user);
            foreach ($sections as $section) {
                $browser->visit("$page/$section");
            }
        });
    })->with(['owner', 'member'])->with([[RESOURCE_APP, ['metrics', 'analytics']], [RESOURCE_SERVICE, ['analytics']], [RESOURCE_DATABASE, ['metrics']]])->with([
        'off' => [fn () => null],
        'on' => [fn () => DB::table('server_settings')->update(['is_metrics_enabled' => true, 'is_traffic_analytics_enabled' => true])],
        'on and running' => [function () {
            DB::table('server_settings')->update(['is_metrics_enabled' => true]);
            resourceState('applications', 'app-shop', ['status' => 'running:healthy']);
            resourceState('standalone_postgresqls', 'postgres-shop', ['status' => 'running:healthy']);
        }],
        'a compose application' => [function () {
            DB::table('server_settings')->update(['is_metrics_enabled' => true]);
            resourceState('applications', 'app-shop', ['build_pack' => 'dockercompose', 'status' => 'degraded:unhealthy']);
        }],
    ]);
});

describe('resource operations', function () {
    it('shows the targets', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            // PHP lists the servers without an order. The rows get the order of their IDs in both runs.
            DB::statement('CLUSTER servers USING servers_pkey');
            $browser->login($user);
            $browser->visit("$page/resource-operations");
        });
    })->with(['owner', 'member', 'granted', 'root'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE]);

    it('moves a resource to another environment', function (string $user, string $page, Closure $bodies) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page, $bodies) {
            $browser->login($user);
            foreach ($bodies() as $body) {
                resourcePost($browser, "$page/resource-operations/move", $body);
            }
        });
    })->with(['owner', 'member', 'granted'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE])->with([
        'other environment' => [fn () => [['environmentId' => DB::table('environments')->where('uuid', 'env-staging')->value('id')]]],
        'same environment' => [fn () => [['environmentId' => DB::table('environments')->where('uuid', 'env-production')->value('id')]]],
        'other team and wrong' => [fn () => [['environmentId' => DB::table('environments')->where('uuid', 'env-blog')->value('id')], ['environmentId' => 99999], ['environmentId' => 'x'], []]],
    ]);

    it('clones a resource', function (string $user, string $page, string $destination) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page, $destination) {
            DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->update(['uuid' => 'network-ten']);
            DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'Foreign')->value('id'))->update(['uuid' => 'network-foreign']);
            $browser->random(array_map(fn (string $host): string => "manual_webhook_secret_$host", ['github', 'gitlab', 'bitbucket', 'gitea']))->login($user);
            resourcePost($browser, "$page/resource-operations/clone", ['destinationUuid' => $destination]);
            resourcePost($browser, "$page/resource-operations/clone", ['cloneVolumeData' => 'x']);
        });
    })->with(['owner', 'member', 'granted'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE])->with(['network-ten', 'network-foreign', 'none']);

    it('clones a resource to another environment', function (string $user, string $page, string $environment) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page, $environment) {
            DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'Node 10')->value('id'))->update(['uuid' => 'network-ten']);
            $browser->random(array_map(fn (string $host): string => "manual_webhook_secret_$host", ['github', 'gitlab', 'bitbucket', 'gitea']))->login($user);
            resourcePost($browser, "$page/resource-operations/clone", ['destinationUuid' => 'network-ten', 'environmentId' => DB::table('environments')->where('uuid', $environment)->value('id') ?? 99999]);
        });
    })->with(['owner', 'granted'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE])->with(['env-blog', 'env-cars', 'none']);
});

/** Sends form requests to the General section of a new database `typed-shop`. */
function resourceDatabaseRequests(string $class, array $values, array $requests, string $user = 'owner', array $replies = [], array $random = [], bool $sameLength = true, ?Closure $prepare = null): void
{
    inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($class, $values, $requests, $user, $replies, $random, $sameLength, $prepare) {
        resourceKey();
        $database = StandalonePostgresql::firstWhere('uuid', 'postgres-shop');
        $class::forceCreate([...$values, 'name' => 'Typed', 'uuid' => 'typed-shop', 'environment_id' => $database->environment_id, 'destination_type' => $database->destination_type, 'destination_id' => $database->destination_id]);
        if ($prepare) {
            $prepare();
        }
        $page = str_replace('postgres-shop', 'typed-shop', RESOURCE_DATABASE);
        $browser->outside(ssh: $replies)->random($random, $sameLength)->login($user);
        $browser->visit($page);
        foreach ($requests as [$path, $body]) {
            resourcePost($browser, "$page/general$path", $body);
        }
        $browser->visit($page);
    });
}

describe('database settings', function () {
    it('shows the settings of a type', function (string $user, string $class, array $values) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $class, $values) {
            $database = StandalonePostgresql::firstWhere('uuid', 'postgres-shop');
            $class::forceCreate([...$values, 'name' => 'Typed <b>', 'uuid' => 'typed-shop', 'environment_id' => $database->environment_id, 'destination_type' => $database->destination_type, 'destination_id' => $database->destination_id]);
            $browser->login($user);
            $browser->visit(str_replace('postgres-shop', 'typed-shop', RESOURCE_DATABASE));
        });
    })->with(['owner', 'member', 'granted'])->with([
        'postgresql' => [StandalonePostgresql::class, ['postgres_password' => 'p @ss', 'is_public' => true, 'public_port' => 5555, 'enable_ssl' => true, 'ssl_mode' => 'verify-full', 'postgres_conf' => "a = 1\n", 'init_scripts' => [['index' => 0, 'filename' => 'one.sql', 'content' => 'SELECT 1'], ['index' => 1, 'filename' => 'two.sql', 'content' => '<b>']]]],
        'mysql' => [StandaloneMysql::class, ['mysql_root_password' => 'root', 'mysql_password' => 'secret', 'status' => 'running:healthy', 'started_at' => '2026-01-01']],
        'mariadb' => [StandaloneMariadb::class, ['mariadb_root_password' => 'root', 'mariadb_password' => 'secret', 'custom_docker_run_options' => '--cap-add X', 'is_log_drain_enabled' => true]],
        'mongodb' => [StandaloneMongodb::class, ['mongo_initdb_root_password' => 'secret', 'enable_ssl' => true]],
        'clickhouse' => [StandaloneClickhouse::class, ['clickhouse_admin_password' => 'secret', 'is_public' => true, 'public_port' => 9999]],
        'influxdb' => [StandaloneInfluxdb::class, ['influxdb_admin_password' => 'secret', 'influxdb_admin_token' => 'token']],
        'redis' => [StandaloneRedis::class, ['enable_ssl' => true, 'redis_conf' => 'maxmemory 1', 'is_public' => true, 'public_port' => 6666]],
        'old redis' => [StandaloneRedis::class, ['image' => 'redis:5.0', 'status' => 'running:healthy']],
        'keydb' => [StandaloneKeydb::class, ['keydb_password' => 'secret', 'keydb_conf' => 'x 1']],
        'dragonfly' => [StandaloneDragonfly::class, ['dragonfly_password' => 'secret', 'enable_ssl' => true]],
    ]);

    it('saves the settings', function (string $class, array $values, array $bodies) {
        resourceDatabaseRequests($class, $values, array_map(fn (array $body): array => ['', $body], $bodies));
    })->with([
        'postgresql' => [StandalonePostgresql::class, ['postgres_password' => 'secret'], [
            ['name' => 'New <b>name</b>', 'description' => 'About', 'portsMappings' => '1000:5432, 2000:5432', 'postgresConf' => 'a = 2', 'publicPort' => '5433', 'publicPortTimeout' => 20],
            ['postgresPassword' => 'wrong pass', 'postgresUser' => '1x', 'image' => '', 'publicPort' => 70000], ['name' => 'x'], ['name' => null, 'publicPort' => '', 'portsMappings' => 'x'],
            ['isPublic' => true, 'publicPort' => null], ['image' => 'postgres:18', 'customDockerRunOptions' => '--cap-add X', 'initScripts' => [['index' => 1]]], []]],
        'an old value' => [StandaloneMysql::class, ['mysql_root_password' => 'old password', 'mysql_password' => 'secret'], [['name' => 'Kept'], ['mysqlRootPassword' => 'other password'], ['mysqlConf' => 'x', 'mysqlDatabase' => 'shop']]],
        'mariadb' => [StandaloneMariadb::class, ['mariadb_root_password' => 'root', 'mariadb_password' => 'secret'], [['mariadbUser' => 'a b', 'mariadbPassword' => 'a|b'], ['mariadbUser' => 'shop', 'mariadbConf' => '']]],
        'mongodb' => [StandaloneMongodb::class, ['mongo_initdb_root_password' => 'secret'], [['mongoConf' => ''], ['mongoConf' => 'a: 1', 'mongoInitdbDatabase' => str_repeat('a', 64)]]],
        'clickhouse before its start' => [StandaloneClickhouse::class, ['clickhouse_admin_password' => 'secret'], [['clickhouseAdminUser' => 'shop', 'clickhouseAdminPassword' => 'new'], ['clickhouseAdminUser' => 'x y']]],
        'influxdb after its start' => [StandaloneInfluxdb::class, ['influxdb_admin_password' => 'secret', 'influxdb_admin_token' => 'token', 'started_at' => '2026-01-01'], [['influxdbOrg' => 'other', 'name' => 'Other'], ['image' => ['x']]]],
        'keydb' => [StandaloneKeydb::class, ['keydb_password' => 'secret'], [['keydbPassword' => 'new', 'keydbConf' => 'a 1'], ['name' => '', 'publicPort' => 'x', 'isLogDrainEnabled' => 'x']]],
        'dragonfly' => [StandaloneDragonfly::class, ['dragonfly_password' => 'secret'], [['dragonflyPassword' => 'new']]],
        'redis' => [StandaloneRedis::class, [], [['redisUsername' => 'shop', 'redisPassword' => 'new', 'redisConf' => 'a 1'], ['redisPassword' => 'a b', 'redisUsername' => ''], ['image' => 'redis:5.0', 'redisUsername' => 'later'], ['redisUsername' => 'old']]],
    ]);

    it('saves the settings only with the rights', function (string $user, string $class, array $values) {
        resourceDatabaseRequests($class, $values, [['', ['name' => 'Other']], ['/public', ['isPublic' => true]], ['/log-drain', ['isLogDrainEnabled' => true]], ['/ssl', ['enableSsl' => true]], ['/ssl/regenerate', []],
            ['/init-scripts', ['new_filename' => 'a.sql', 'new_content' => 'x']], ['/init-scripts/save', ['originalFilename' => 'a.sql']], ['/init-scripts/delete', ['filename' => 'a.sql']], ['/keep-data-volume', []],
            ['/proxy-logs', []], ['/proxy-logs/copy', []], ['/proxy-logs/download', []]], $user);
    })->with(['member', 'granted', 'undecided'])->with([
        [StandalonePostgresql::class, ['postgres_password' => 'secret']], [StandaloneRedis::class, []], [StandaloneClickhouse::class, ['clickhouse_admin_password' => 'secret']],
    ]);

    it('opens and closes the public port', function (array $values, array $bodies, array $replies = []) {
        resourceDatabaseRequests(StandalonePostgresql::class, ['postgres_password' => 'secret', ...$values], array_map(fn (array $body): array => ['/public', $body], $bodies), replies: $replies);
    })->with([
        'stopped' => [[], [['isPublic' => true], ['isPublic' => true, 'publicPort' => 5555], ['isPublic' => 'x'], []]],
        'running' => [['status' => 'running:healthy'], [['isPublic' => true, 'publicPort' => 5555, 'name' => 'Open'], ['isPublic' => false]]],
        'an IPv6 network' => [['status' => 'running:healthy', 'public_port' => 5555, 'public_port_timeout' => 9], [['isPublic' => true]], [['match' => 'EnableIPv6', 'stdout' => 'true']]],
        'used port' => [['status' => 'running:healthy', 'public_port' => 5555], [['isPublic' => true]], [['match' => 'docker compose', 'stderr' => 'Bind for 0.0.0.0:5555 failed: port is already allocated', 'exit_code' => 1]]],
        'failed start' => [['status' => 'running:healthy', 'public_port' => 5555], [['isPublic' => true]], [['match' => 'docker compose', 'stderr' => 'no <space>', 'exit_code' => 1]]],
        'failed stop' => [['status' => 'running:healthy', 'public_port' => 5555, 'is_public' => true], [['isPublic' => false]], [['match' => 'docker rm', 'stderr' => 'no', 'exit_code' => 1]]],
        'wrong name' => [['status' => 'running:healthy', 'public_port' => 5555], [['isPublic' => true, 'name' => 'x']]],
    ]);

    it('changes the log drain', function (bool $drained) {
        resourceDatabaseRequests(StandalonePostgresql::class, ['postgres_password' => 'secret'], [['/log-drain', ['isLogDrainEnabled' => true, 'description' => 'Drained']], ['/log-drain', ['isLogDrainEnabled' => false]],
            ['/log-drain', ['isLogDrainEnabled' => true, 'name' => 'x']], ['/log-drain', []]], prepare: fn () => $drained && DB::table('server_settings')->update(['logdrain_type' => 'custom']));
    })->with([true, false]);

    it('changes the SSL settings', function (string $class, array $values) {
        resourceDatabaseRequests($class, $values, [['/ssl', ['enableSsl' => true, 'sslMode' => 'verify-full']], ['/ssl', ['enableSsl' => false]], ['/ssl', ['sslMode' => 'x']], ['/ssl/regenerate', []]]);
    })->with([
        [StandalonePostgresql::class, ['postgres_password' => 'secret']], [StandaloneMysql::class, ['mysql_root_password' => 'root', 'mysql_password' => 'secret']], [StandaloneRedis::class, []],
        [StandaloneClickhouse::class, ['clickhouse_admin_password' => 'secret']],
    ]);

    it('makes a new certificate', function (string $class, array $values) {
        resourceDatabaseRequests($class, $values, [['/ssl/regenerate', []]], random: ['ssl_certificate', 'ssl_private_key', 'content', 'validUntil', 'valid_until'], sameLength: false, prepare: function () {
            $server = StandalonePostgresql::firstWhere('uuid', 'postgres-shop')->destination->server;
            SslHelper::generateSslCertificate(commonName: 'Coolify CA Certificate', serverId: $server->id, isCaCertificate: true, validityDays: 3650);
            $typed = collect([StandalonePostgresql::class, StandaloneMongodb::class])->map(fn (string $class) => $class::firstWhere('uuid', 'typed-shop'))->filter()->sole();
            DB::table('ssl_certificates')->insert(['ssl_certificate' => encrypt('old', false), 'ssl_private_key' => encrypt('old', false), 'resource_type' => $typed->getMorphClass(), 'resource_id' => $typed->id, 'server_id' => $server->id,
                'configuration_dir' => '/data/coolify/databases/typed-shop', 'mount_path' => '/certs', 'subject_alternative_names' => '["DNS:other.test"]', 'common_name' => 'typed-shop', 'valid_until' => '2026-01-01', 'created_at' => now(), 'updated_at' => now()]);
        });
    })->with([[StandalonePostgresql::class, ['postgres_password' => 'secret']], [StandaloneMongodb::class, ['mongo_initdb_root_password' => 'secret']]]);

    it('changes the init scripts', function (array $replies) {
        resourceDatabaseRequests(StandalonePostgresql::class, ['postgres_password' => 'secret', 'init_scripts' => [['index' => 0, 'filename' => "old it's.sql", 'content' => 'SELECT 0']]], [
            ['/init-scripts', ['new_filename' => 'one.sql', 'new_content' => 'SELECT 1']], ['/init-scripts', ['new_filename' => 'one.sql', 'new_content' => 'x']], ['/init-scripts', ['new_filename' => '../<one>.sql', 'new_content' => 'x']],
            ['/init-scripts', ['new_filename' => 'a b.sql', 'new_content' => 'x']], ['/init-scripts', []], ['/init-scripts/save', ['originalFilename' => 'one.sql', 'filename' => 'two.sql', 'content' => 'SELECT 2']],
            ['/init-scripts/save', ['originalFilename' => "old it's.sql", 'filename' => "old it's.sql", 'content' => '']], ['/init-scripts/save', ['originalFilename' => 'two.sql', 'filename' => "old it's.sql", 'content' => 'x']],
            ['/init-scripts/save', ['originalFilename' => 'none.sql', 'filename' => 'three.sql', 'content' => 'x']], ['/init-scripts/save', ['originalFilename' => 'three.sql', 'filename' => 'a/b', 'content' => 'x']],
            ['/init-scripts/delete', ['filename' => "old it's.sql"]], ['/init-scripts/delete', ['filename' => 'none.sql']], ['/init-scripts/delete', []],
        ], replies: $replies);
    })->with(['works' => [[]], 'failed command' => [[['match' => 'rm -f', 'stderr' => 'no <space>', 'exit_code' => 1]]]]);

    it('keeps the data volume', function (string $mounts, bool $stored) {
        resourceDatabaseRequests(StandaloneClickhouse::class, ['clickhouse_admin_password' => 'secret'], [['/keep-data-volume', []], ['/keep-data-volume', []]], replies: [['match' => 'docker inspect', 'stdout' => $mounts]],
            prepare: function () use ($stored) {
                DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
                $stored || DB::table('local_persistent_volumes')->delete();
            });
    })->with(['volume '.str_repeat('a1', 32), 'bind /data', ''])->with([true, false]);

    it('reads the logs of the public port', function (array $replies, bool $reachable) {
        resourceDatabaseRequests(StandalonePostgresql::class, ['postgres_password' => 'secret', 'is_public' => true, 'public_port' => 5555], [
            ['/proxy-logs', []], ['/proxy-logs', ['lines' => 5, 'since' => '2026-01-01T00:00:00.000000000Z']], ['/proxy-logs', ['lines' => -1, 'since' => 'x']], ['/proxy-logs/copy', ['timestamps' => false]], ['/proxy-logs/copy', ['hide_secrets' => 'x']],
            ['/proxy-logs/copy', ['hide_secrets' => false, 'lines' => 70000]], ['/proxy-logs/download', []], ['/proxy-logs/download', ['timestamps' => false]],
        ], replies: $replies, prepare: fn () => DB::table('server_settings')->update(['is_reachable' => $reachable, 'is_usable' => true]));
    })->with(['lines' => [[['match' => 'docker logs', 'stdout' => "2026-01-01T00:00:01.000000000Z password secret\n2026-01-01T00:00:02.000000000Z <b>"]], true], 'failed' => [[['match' => 'docker logs', 'stderr' => 'no', 'exit_code' => 1]], true], 'unreachable' => [[], false]]);

    it('shows the end of a certificate', function (string $until) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($until) {
            $database = StandalonePostgresql::firstWhere('uuid', 'postgres-shop');
            $database->forceFill(['enable_ssl' => true])->saveQuietly();
            DB::table('ssl_certificates')->insert(['ssl_certificate' => 'x', 'ssl_private_key' => 'x', 'resource_type' => $database->getMorphClass(), 'resource_id' => $database->id, 'server_id' => $database->destination->server_id,
                'common_name' => 'postgres-shop', 'valid_until' => $until, 'created_at' => now(), 'updated_at' => now()]);
            $browser->login();
            $browser->visit(RESOURCE_DATABASE);
        });
    })->with(['expired' => '2020-01-02 03:04:05', 'soon' => fn () => now()->addDays(9)->toDateString(), 'later' => '2099-01-02 03:04:05']);
});

describe('resource logs page', function () {
    it('shows the frame of the logs', function (string $user, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $page) {
            resourceSettings(['is_include_timestamps' => true]);
            $browser->login($user);
            $browser->get("$page/logs?ui=svelte");
            foreach (['', '?pull_request_id=4&service=web%20&archive=a/b', '?pull_request_id=&service='] as $query) {
                $browser->visit("$page/logs$query");
            }
        });
    })->with(['owner', 'member', 'granted', 'root'])->with([RESOURCE_APP, RESOURCE_SERVICE, RESOURCE_DATABASE]);

    it('remembers the timestamps', function (string $user, string $type, string $uuid, string $page) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $page) {
            $service = Service::firstWhere('uuid', 'service-shop')->id;
            ServiceApplication::create(['name' => 'web', 'uuid' => 'part-web', 'service_id' => $service]);
            ServiceDatabase::create(['name' => 'store-main', 'uuid' => 'part-store', 'service_id' => $service]);
            $browser->login($user);
            $browser->visit("$page/logs");
            foreach ([['timestamps' => true, 'container' => 'web-service-shop'], ['timestamps' => '1', 'container' => 'store-main-service'], ['timestamps' => true, 'container' => 'web'], ['timestamps' => false], ['timestamps' => 'x'], ['container' => ['x']]] as $body) {
                resourcePost($browser, "/resources/logs/$type/$uuid/timestamps", $body);
            }
            resourcePost($browser, "/resources/logs/$type/none/timestamps", ['timestamps' => true]);
            $browser->visit("$page/logs");
        });
    })->with(['owner', 'member', 'granted'])->with([
        ['application', 'app-shop', RESOURCE_APP], ['service', 'service-shop', RESOURCE_SERVICE], ['database', 'postgres-shop', RESOURCE_DATABASE],
    ]);

    it('sends a guest to the login', function () {
        inBothRuntimes(fn (LaravelGoWebBrowser $browser) => $browser->visit(RESOURCE_APP.'/logs'));
    });
});

describe('application settings', function () {
    it('shows the settings', function (string $user, Closure $prepare) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $prepare) {
            $prepare();
            $browser->login($user);
            $browser->visit(RESOURCE_APP);
            $browser->visit(RESOURCE_APP);
        });
    })->with(['owner', 'member', 'granted', 'root'])->with([
        'as created' => [fn () => null],
        'values' => [function () {
            resourceState('applications', 'app-shop', ['build_pack' => 'dockerfile', 'fqdn' => 'https://shop.test, http://b.shop.test:81,', 'dockerfile' => "FROM x\n", 'ports_exposes' => '80,3000', 'custom_labels' => base64_encode(base64_encode("a=b\nc=d")),
                'custom_nginx_configuration' => base64_encode('server {}'), 'http_basic_auth_password' => encrypt('secret', false), 'http_basic_auth_hash_algorithm' => 'argon2id', 'docker_registry_image_name' => 'ghcr.io/shop',
                'custom_network_aliases' => 'a,b', 'git_commit_sha' => str_repeat('a1', 20), 'install_command' => 'npm i', 'pre_deployment_command' => 'x', 'custom_docker_run_options' => '--init']);
            resourceSettings(['is_static' => true, 'is_spa' => true, 'dismissed_recommendations' => json_encode(['use-railpack'])]);
            EnvironmentVariable::create(['key' => 'PORT', 'value' => '3000', 'is_buildtime' => true, 'is_preview' => false, 'resourceable_type' => Application::class, 'resourceable_id' => Application::firstWhere('uuid', 'app-shop')->id]);
        }],
        'nixpacks behind a proxy' => [function () {
            DB::table('servers')->update(['proxy' => json_encode(['type' => 'TRAEFIK', 'status' => 'running'])]);
            resourceState('applications', 'app-shop', ['build_pack' => 'nixpacks', 'fqdn' => 'https://shop.test', 'custom_labels' => 'plain=label']);
        }],
        'dismissed' => [function () {
            resourceState('applications', 'app-shop', ['build_pack' => 'nixpacks']);
            resourceSettings(['dismissed_recommendations' => json_encode(['use-railpack'])]);
        }],
        'labels are made' => [function () {
            DB::table('servers')->update(['proxy' => json_encode(['type' => 'CADDY', 'status' => 'running'])]);
            resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.test', 'custom_labels' => null]);
        }],
        'own labels' => [function () {
            resourceState('applications', 'app-shop', ['custom_labels' => null]);
            resourceSettings(['is_container_label_readonly_enabled' => false, 'has_unlinked_config_file' => true]);
        }],
        'archive site' => [fn () => resourceState('applications', 'app-shop', ['is_archive_source' => true, 'build_pack' => 'static', 'git_commit_sha' => str_repeat('b', 40)])],
        'build server' => [fn () => DB::table('server_settings')->update(['server_role' => 'build', 'is_reachable' => true, 'is_usable' => true])],
        'fallback' => [function () {
            DB::table('teams')->update(['is_build_server_fallback_enabled' => true]);
            DB::table('server_settings')->update(['server_role' => 'deployment']);
        }],
    ]);

    it('dismisses and restores a recommendation', function (string $user) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            resourceState('applications', 'app-shop', ['build_pack' => 'nixpacks']);
            $browser->login($user);
            $browser->visit(RESOURCE_APP);
            foreach (['dismiss', 'dismiss', 'restore', 'restore'] as $action) {
                resourcePost($browser, RESOURCE_APP."/general/recommendations/$action", ['recommendation' => 'use-railpack']);
            }
            foreach ([['recommendation' => 'none'], ['recommendation' => ['x']], []] as $body) {
                resourcePost($browser, RESOURCE_APP.'/general/recommendations/dismiss', $body);
            }
        });
    })->with(['owner', 'member', 'granted']);
});

/** The form of the General section with the values of app-shop. */
function resourceGeneralForm(array $changes = []): array
{
    $app = Application::firstWhere('uuid', 'app-shop');
    $text = ['name' => $app->name, 'description' => null, 'installCommand' => null, 'buildCommand' => null, 'startCommand' => null, 'buildPack' => $app->build_pack, 'staticImage' => 'nginx:alpine', 'baseDirectory' => '/',
        'publishDirectory' => null, 'portsExposes' => $app->ports_exposes, 'portsMappings' => null, 'customNetworkAliases' => null, 'dockerfile' => null, 'dockerfileLocation' => null, 'dockerfileTargetBuild' => null,
        'dockerRegistryImageName' => null, 'dockerRegistryImageTag' => null, 'dockerComposeLocation' => '/docker-compose.yaml', 'dockerComposeCustomStartCommand' => null, 'dockerComposeCustomBuildCommand' => null, 'customLabels' => null,
        'customDockerRunOptions' => null, 'customDockerBuildOptions' => null, 'preDeploymentCommand' => null, 'preDeploymentCommandContainer' => null, 'postDeploymentCommand' => null, 'postDeploymentCommandContainer' => null,
        'customNginxConfiguration' => null, 'httpBasicAuthUsername' => null, 'httpBasicAuthPassword' => null, 'httpBasicAuthHashAlgorithm' => 'bcrypt', 'ipAllowlist' => null, 'watchPaths' => null];
    $flags = ['isHttpBasicAuthEnabled' => false, 'isStatic' => false, 'isSpa' => false, 'isBuildServerEnabled' => false, 'isPreserveRepositoryEnabled' => false, 'isContainerLabelEscapeEnabled' => true, 'isContainerLabelReadonlyEnabled' => true];

    return [...$text, ...$flags, 'httpBasicAuthBcryptCost' => 10, 'httpBasicAuthArgon2idMemoryCost' => 65536, 'httpBasicAuthArgon2idTimeCost' => 4, ...$changes];
}

/** @param list<array{0: string, 1?: array<string, mixed>, 2?: array<string, mixed>}> $requests The action, the changed fields, and the values next to the form. */
function resourceGeneralRequests(string $user, array $requests, ?Closure $prepare = null, array $outside = []): void
{
    inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $requests, $prepare, $outside) {
        resourceKey();
        $prepare && $prepare();
        $browser->outside($outside)->login($user);
        $browser->visit(RESOURCE_APP);
        foreach ($requests as $request) {
            resourcePost($browser, RESOURCE_APP.'/general'.$request[0], ['form' => resourceGeneralForm($request[1] ?? []), ...$request[2] ?? []]);
        }
        $browser->visit(RESOURCE_APP);
    });
}

function resourceProxy(string $type): void
{
    DB::table('servers')->update(['proxy' => json_encode(['type' => $type, 'status' => 'running'])]);
}

describe('application form', function () {
    it('saves the form', function (string $user, array $requests, ?Closure $prepare = null) {
        resourceGeneralRequests($user, $requests, $prepare);
    })->with([
        'plain' => ['owner', [['', ['name' => 'New name', 'description' => 'About']], ['', ['name' => 'New <b>']], ['', ['name' => 'Newer', 'watchPaths' => "a/**\n!b", 'customNetworkAliases' => 'one, two', 'ipAllowlist' => '10.0.0.0/8, 1.1.1.1']]]],
        'with a grant' => ['granted', [['', ['name' => 'Other', 'isBuildServerEnabled' => true]], ['/instant-save', ['isBuildServerEnabled' => true]], ['/instant-save', ['isStatic' => true]]]],
        'without the right' => ['member', [['', ['name' => 'Other']], ['/instant-save'], ['/build-pack'], ['/nginx', [], ['type' => 'spa']], ['/reset-labels'], ['/internal-hostname'], ['/recommendations/apply', [], ['recommendation' => 'use-railpack']]]],
        'invalid values' => ['owner', [['', ['name' => 'x', 'installCommand' => 'a; b']], ['', ['name' => null]], ['', ['portsExposes' => '80, x', 'baseDirectory' => 'x', 'staticImage' => 'x']], ['', ['portsExposes' => '70000']], ['', ['portsMappings' => 'x']],
            ['', ['httpBasicAuthBcryptCost' => 20, 'httpBasicAuthPassword' => str_repeat('a', 73)]], ['', ['httpBasicAuthHashAlgorithm' => 'argon2id']], ['', ['httpBasicAuthHashAlgorithm' => 'md5']], ['', ['ipAllowlist' => 'x']], ['', ['customDockerBuildOptions' => '--x']],
            ['', ['dockerfileLocation' => 'a b', 'dockerRegistryImageName' => 'A b', 'dockerRegistryImageTag' => '-', 'preDeploymentCommandContainer' => ' a b']], ['/instant-save', ['startCommand' => '`x`']], ['/build-pack', ['buildCommand' => '`x`']], ['/nginx', ['buildCommand' => '`x`'], ['type' => 'spa']]]],
        'a wrong request' => ['owner', [['', ['isStatic' => null, 'name' => ['x'], 'httpBasicAuthBcryptCost' => 'x']], ['', [], ['form' => 'x']], ['', [], ['form' => []]], ['/nginx', [], ['type' => 'x']], ['/nginx', [], ['type' => 'spa', 'password' => 'wrong']]]],
        'commands' => ['owner', [['', ['installCommand' => 'npm ci && npm test', 'buildCommand' => 'npm run build', 'startCommand' => 'npm start', 'preDeploymentCommand' => 'php artisan migrate', 'preDeploymentCommandContainer' => 'web', 'postDeploymentCommand' => 'x', 'customDockerRunOptions' => ' --cap-add X ', 'customDockerBuildOptions' => '--no-cache-filter a']]]],
        'a stored command' => ['owner', [['', ['installCommand' => 'a; b']], ['', ['installCommand' => 'a; c']]], fn () => resourceState('applications', 'app-shop', ['install_command' => 'a; b'])],
        'paths' => ['owner', [['', ['baseDirectory' => '/app/', 'publishDirectory' => '/dist/', 'dockerfileLocation' => '/Dockerfile.prod', 'portsMappings' => '8080:80, 8443:443', 'portsExposes' => ' 80, 3000 ']]]],
        'a Dockerfile' => ['owner', [['', ['buildPack' => 'dockerfile', 'dockerfile' => "FROM nginx\nEXPOSE 8080\nHEALTHCHECK --interval=7s CMD curl localhost\n", 'portsExposes' => null]], ['', ['buildPack' => 'dockerfile', 'dockerfile' => 'FROM nginx', 'portsExposes' => null]]], function () {
            resourceState('applications', 'app-shop', ['build_pack' => 'dockerfile', 'dockerfile' => 'FROM x', 'health_check_enabled' => false]);
        }],
        'an image' => ['owner', [['', ['buildPack' => 'dockerimage', 'dockerRegistryImageName' => null]], ['', ['buildPack' => 'dockerimage', 'dockerRegistryImageName' => 'nginx', 'dockerRegistryImageTag' => '1.27']]], fn () => resourceState('applications', 'app-shop', ['build_pack' => 'dockerimage', 'docker_registry_image_name' => 'nginx'])],
        'a shared image' => ['owner', [['', ['dockerRegistryImageName' => 'ghcr.io/shop/web']], ['/instant-save', ['dockerRegistryImageName' => 'ghcr.io/shop/web']]], function () {
            $other = Application::firstWhere('uuid', 'app-shop')->replicate(['additional_servers_count', 'additional_networks_count']);
            $other->forceFill(['uuid' => 'app-twin', 'name' => 'Twin <b>', 'docker_registry_image_name' => 'ghcr.io/shop/web', 'fqdn' => null, 'build_pack' => 'nixpacks'])->saveQuietly();
        }],
        'labels of Traefik' => ['owner', [['', ['portsExposes' => '3000']], ['', ['isContainerLabelEscapeEnabled' => false, 'portsExposes' => '3000']], ['/reset-labels']], function () {
            resourceProxy('TRAEFIK');
            resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.test']);
        }],
        'labels of Caddy with a password' => ['owner', [['/instant-save', ['httpBasicAuthUsername' => 'admin', 'httpBasicAuthPassword' => null, 'isHttpBasicAuthEnabled' => true]], ['/instant-save', ['isHttpBasicAuthEnabled' => false]]], function () {
            resourceProxy('CADDY');
            resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.test']);
        }],
        'own labels' => ['owner', [['', ['isContainerLabelReadonlyEnabled' => false, 'customLabels' => "a=b\nc=d"]], ['', ['isContainerLabelReadonlyEnabled' => false, 'customLabels' => null]], ['/reset-labels', ['isContainerLabelReadonlyEnabled' => false]],
            ['/instant-save', ['customLabels' => 'e=f', 'isContainerLabelReadonlyEnabled' => true]], ['/instant-save', ['isContainerLabelReadonlyEnabled' => true], ['confirmManagedLabels' => true]]], function () {
                resourceProxy('TRAEFIK');
                resourceSettings(['is_container_label_readonly_enabled' => false]);
                resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.test', 'custom_labels' => base64_encode("traefik.enable=true\ntraefik.http.routers.x.rule=Host(`lost.test`) || Host(`shop.test`)\ntraefik.http.routers.x.tls=true")]);
            }],
        'a domain with sslip' => ['owner', [['', ['name' => 'Sslip']]], fn () => resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.1.2.3.4.sslip.io'])],
        'a domain in use' => ['owner', [['', ['name' => 'Taken']], ['', ['name' => 'Taken'], ['forceSaveDomains' => true]]], function () {
            resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.test,http://coolify.test']);
            $other = Application::firstWhere('uuid', 'app-shop')->replicate(['additional_servers_count', 'additional_networks_count']);
            $other->forceFill(['uuid' => 'app-twin', 'name' => 'Twin <b>', 'fqdn' => 'http://shop.test'])->saveQuietly();
        }],
        'a domain that DNS does not know' => ['owner', [['', ['name' => 'DNS']]], function () {
            DB::table('instance_settings')->update(['is_dns_validation_enabled' => true, 'custom_dns_servers' => '127.0.0.1']);
            DB::table('servers')->update(['ip' => '203.0.113.7']);
            resourceWithoutExtraServer();
            resourceState('applications', 'app-shop', ['fqdn' => 'https://shop.test,https://b.shop.test']);
        }],
        'switches' => ['owner', [['/instant-save', ['isStatic' => true]], ['/instant-save', ['isStatic' => true, 'isSpa' => true, 'name' => 'Not saved']], ['/instant-save', ['isStatic' => true, 'isPreserveRepositoryEnabled' => true]], ['/instant-save', ['isBuildServerEnabled' => true]]]],
        'files of git' => ['owner', [['/instant-save', ['isPreserveRepositoryEnabled' => false]]], function () {
            resourceSettings(['is_preserve_repository_enabled' => true]);
            DB::table('local_file_volumes')->update(['is_based_on_git' => true]);
        }],
        'build packs' => ['owner', [['/build-pack', ['buildPack' => 'static']], ['/build-pack', ['buildPack' => 'railpack', 'customNginxConfiguration' => 'server {}']], ['/build-pack', ['buildPack' => 'dockerfile', 'isStatic' => true]], ['/build-pack', ['buildPack' => 'nixpacks', 'name' => 'x']]], fn () => resourceProxy('TRAEFIK')],
        'Nginx' => ['owner', [['/nginx', [], ['type' => 'spa', 'password' => LARAVEL_GO_WEB_PASSWORD]], ['/nginx', [], ['type' => 'static', 'password' => LARAVEL_GO_WEB_PASSWORD]]]],
        'managed by a file' => ['owner', [['', ['name' => 'Other']]], fn () => resourceState('applications', 'app-shop', ['config_key' => 'shop'])],
    ]);

    it('applies a recommendation', function (string $name, string $pack) {
        resourceGeneralRequests('owner', [['/recommendations/apply', [], ['recommendation' => $name]], ['/recommendations/apply', [], ['recommendation' => 'x']]], function () use ($pack) {
            resourceProxy('TRAEFIK');
            resourceState('applications', 'app-shop', ['build_pack' => $pack, 'fqdn' => 'https://shop.test', 'custom_labels' => base64_encode('old=label')]);
        });
    })->with([['use-build-secrets', 'dockerfile'], ['use-railpack', 'nixpacks'], ['use-proxy-retry', 'static']]);

    it('finds the name of the container', function (string $user, array $outside) {
        resourceGeneralRequests($user, [['/internal-hostname']], fn () => DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]), $outside);
    })->with(['owner', 'member'])->with([
        'running' => [[['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'a', 'Names' => 'one', 'State' => 'exited', 'Labels' => ''])."\n".json_encode(['ID' => 'b', 'Names' => 'two', 'State' => 'running', 'Labels' => ''])]]],
        'stopped' => [[['match' => 'docker ps', 'stdout' => json_encode(['ID' => 'a', 'Names' => 'one', 'State' => 'exited', 'Labels' => ''])]]],
        'none' => [[['match' => 'docker ps', 'stdout' => '']]],
        'failed' => [[['match' => 'docker ps', 'stderr' => 'no', 'exit_code' => 1]]],
    ]);
});

/** @param list<array<string, mixed>> $containers */
function resourceDocker(array $containers): string
{
    return implode("\n", array_map(fn (array $container): string => json_encode(['Command' => 'x', 'ID' => 'abcdef012345', 'Labels' => 'coolify.managed=true', 'Names' => 'app-shop-1', 'State' => 'running', ...$container]), $containers));
}

describe('resource log reads', function () {
    it('lists the containers', function (string $user, string $type, string $uuid, string $page, string $docker, string $archives = '', array $bodies = [[]], ?Closure $prepare = null) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $page, $docker, $archives, $bodies, $prepare) {
            resourceKey();
            DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
            $prepare && $prepare();
            $browser->login($user);
            $browser->visit("$page/logs");
            $browser->outside([['match' => 'container-logs', 'stdout' => $archives], ['match' => 'docker ps', 'stdout' => $docker]]);
            foreach ($bodies as $body) {
                resourcePost($browser, "/resources/logs/$type/$uuid/targets", $body);
            }
        });
    })->with([
        'application' => ['owner', 'application', 'app-shop', RESOURCE_APP, resourceDocker([
            [], ['ID' => 'b', 'Names' => 'app-shop-2', 'State' => 'exited'], ['ID' => 'c', 'Names' => 'app-shop-pr-7', 'State' => 'restarting', 'Labels' => 'coolify.pullRequestId=7,coolify.name=shop'], ['ID' => 'c'],
            ['ID' => 'd', 'Names' => 'app-shop-pr-12', 'Labels' => 'coolify.pullRequestId=12'], ['ID' => 'e', 'Names' => 'bad name'],
        ]), "1700000000.5 app-shop-0.aaaaaaaaaaaa.log\n1767225600.1 app-shop-9.bbbbbbbbbbbb.log\n1767225600.1 app-shop-1.abcdef012345.log\nx y\n5 wrong.log", [
            [], ['deployment' => '7'], ['deployment' => '99', 'service' => 'none'], ['archive' => 'server/x'], ['deployment' => ['x']], ['service' => 'App Shop'],
        ]],
        'nothing' => ['owner', 'application', 'app-shop', RESOURCE_APP, '', '1700000000.5 app-shop-0.aaaaaaaaaaaa.log'],
        'no json' => ['owner', 'application', 'app-shop', RESOURCE_APP, "Error: x\n{}"],
        'member' => ['member', 'application', 'app-shop', RESOURCE_APP, resourceDocker([[]])],
        'service' => ['owner', 'service', 'service-shop', RESOURCE_SERVICE, resourceDocker([
            ['ID' => 'a', 'Names' => 'web-1', 'Labels' => 'com.docker.compose.service=web'], ['ID' => 'b', 'Names' => 'web-0', 'State' => 'exited', 'Labels' => 'com.docker.compose.service=web'],
            ['ID' => 'c', 'Names' => 'db-1', 'State' => 'exited', 'Labels' => 'com.docker.compose.service=Db'], ['ID' => 'd', 'Names' => 'cache-1', 'State' => 'starting', 'Labels' => 'com.docker.compose.service=cache'],
        ]), '', [[], ['service' => 'Db'], ['service' => 'web'], ['service' => 'cache']]],
        'database' => ['owner', 'database', 'postgres-shop', RESOURCE_DATABASE, resourceDocker([['Names' => 'postgres-shop']])],
        'swarm' => ['owner', 'application', 'app-shop', RESOURCE_APP, '', '', [[]], fn () => DB::table('server_settings')->update(['is_swarm_manager' => true])],
        'unreachable' => ['owner', 'application', 'app-shop', RESOURCE_APP, '', '', [[]], fn () => DB::table('server_settings')->update(['is_reachable' => false])],
        'archives on' => ['owner', 'application', 'app-shop', RESOURCE_APP, resourceDocker([[]]), '', [[]], fn () => DB::table('server_settings')->update(['is_container_log_archive_enabled' => true])],
    ]);

    it('says that a server does not answer', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            resourceKey();
            DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
            $browser->login();
            $browser->visit(RESOURCE_APP.'/logs');
            $browser->outside([['match' => 'docker ps', 'stderr' => 'no <docker>', 'exit_code' => 1]]);
            resourcePost($browser, '/resources/logs/application/app-shop/targets');
        });
    });

    it('reads, copies and downloads logs', function (string $user, string $type, string $uuid, string $page, Closure $bodies) {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $type, $uuid, $page, $bodies) {
            resourceKey();
            DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true]);
            EnvironmentVariable::create(['key' => 'TOKEN', 'value' => 'hidden-value-1', 'is_preview' => false, 'resourceable_type' => Application::class, 'resourceable_id' => Application::firstWhere('uuid', 'app-shop')->id]);
            $browser->login($user);
            $browser->visit("$page/logs");
            $browser->outside([
                ['match' => 'find ', 'stdout' => '1700000000.5 app-shop-0.aaaaaaaaaaaa.log'],
                ['match' => 'docker ps', 'stdout' => resourceDocker([['Names' => 'app-shop-1'], ['ID' => 'b', 'Names' => '/app-shop-2'], ['ID' => 'c', 'Names' => 'app-shop-pr-7']])],
                ['match' => 'app-shop-2', 'stdout' => "2026-01-01T00:00:01Z two\n\nno time"],
                ['match' => 'docker logs', 'stdout' => "2026-01-01T00:00:02.5Z \e[31mhidden-value-1\e[0m\n2026-01-01T00:00:01Z password=hunter2\n"],
                ['match' => 'cat ', 'stdout' => '2026-01-01T00:00:02Z archived'],
            ]);
            foreach ($bodies() as $body) {
                foreach (['read', 'copy', 'download'] as $action) {
                    resourcePost($browser, "/resources/logs/$type/$uuid/$action", $body);
                }
            }
        });
    })->with(['owner', 'member', 'granted'])->with([
        'application' => ['application', 'app-shop', RESOURCE_APP, function () {
            $server = DB::table('servers')->where('id', Application::firstWhere('uuid', 'app-shop')->destination->server_id)->value('uuid');
            $foreign = DB::table('servers')->where('name', 'Foreign')->value('uuid');
            $one = ['server' => $server, 'container' => 'app-shop-1'];

            return [
                $one, [...$one, 'lines' => -1, 'hide_secrets' => false], [...$one, 'lines' => '20', 'timestamps' => false], [...$one, 'lines' => 'x', 'since' => '2026-01-01T00:00:01.123456789Z'], [...$one, 'since' => 'x; y', 'lines' => 99999],
                [...$one, 'hide_secrets' => 'x'], ['server' => $server, 'container' => 'app-shop-pr-7'], ['server' => $server, 'container' => 'other'], ['server' => $server, 'container' => 'a;b'], ['server' => $server], ['server' => $foreign, 'container' => 'app-shop-1'], [],
                ['server' => ['x']], ['archive' => "$server/app-shop-0.aaaaaaaaaaaa.log"], ['archive' => "$server/app-shop-0.aaaaaaaaaaaa.log", 'timestamps' => false, 'lines' => 5, 'since' => ''], ['archive' => "$server/app-shop-0.bbbbbbbbbbbb.log"], ['archive' => 'x'], ['archive' => ['x']],
                ['sources' => [[...$one, 'label' => 'first'], ['server' => $server, 'container' => 'app-shop-2', 'label' => 'second']], 'timestamps' => false], ['sources' => [[...$one, 'label' => 'first'], [...$one, 'label' => 'second']], 'since' => ['first' => '2026-01-01T00:00:01Z', 'second' => 'x']],
                ['sources' => [[...$one, 'label' => 'first'], [...$one, 'label' => 'first']]], ['sources' => [[...$one, 'label' => 'first'], [...$one, 'container' => 'other', 'label' => 'second']]], ['sources' => [[...$one, 'label' => 'first']]], ['sources' => ['x']],
            ];
        }],
        'database' => ['database', 'postgres-shop', RESOURCE_DATABASE, fn () => [['server' => DB::table('servers')->where('id', StandalonePostgresql::firstWhere('uuid', 'postgres-shop')->destination->server_id)->value('uuid'), 'container' => 'app-shop-1']]],
        'service' => ['service', 'service-shop', RESOURCE_SERVICE, fn () => [['server' => DB::table('servers')->where('id', Service::firstWhere('uuid', 'service-shop')->server_id)->value('uuid'), 'container' => 'app-shop-1']]],
    ]);
});
