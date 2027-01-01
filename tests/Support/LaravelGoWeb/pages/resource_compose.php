<?php

use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\PrivateKey;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\Team;
use Illuminate\Support\Facades\DB;

const COMPOSE_APP = '/project/project-shop/environment/env-production/application/app-shop';
const COMPOSE_SERVICE = '/project/project-shop/environment/env-production/service/service-shop';
const COMPOSE_FILE = <<<'YAML'
    services:
      web-app:
        image: 'nginx:1.27'
        environment:
          - SERVICE_FQDN_WEB_80
          - 'MODE=${MODE:-production}'
        volumes:
          - './nginx.conf:/etc/nginx/nginx.conf'
          - 'data:/data'
      worker:
        image: 'busybox:1'
    YAML;
const COMPOSE_BROKEN = "services:\n  web:\n    image: [nginx\n";

function composePost(LaravelGoWebBrowser $browser, string $path, array $body = []): object
{
    return composeSend($browser, COMPOSE_APP.$path, $body);
}

function composeSend(LaravelGoWebBrowser $browser, string $path, array $body): object
{
    $reply = $browser->send('POST', $path, $body, ['Accept' => 'application/json', 'Content-Type' => 'application/json', 'X-Requested-With' => 'XMLHttpRequest',
        'X-XSRF-TOKEN' => rawurldecode($browser->cookies['XSRF-TOKEN-HTTP'] ?? '')]);

    return (object) ['status' => $reply->status, 'body' => json_decode($reply->body)];
}

/** app-shop as a Compose application on one server. */
function composeShop(array $values = [], array $settings = [], string $sshUser = 'root'): void
{
    // The names of the containers have the time otherwise, so that a parse in the next second changes the application.
    $settings += ['is_consistent_container_name_enabled' => true];
    static $pair;
    $pair ??= PrivateKey::generateNewKeyPair('ed25519');
    DB::table('private_keys')->insertOrIgnore(['id' => 1, 'uuid' => 'server-key', 'name' => 'Servers', 'private_key' => encrypt($pair['private_key'], false),
        'team_id' => DB::table('projects')->where('uuid', 'project-shop')->value('team_id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
    DB::table('servers')->update(['private_key_id' => 1, 'user' => $sshUser]);
    DB::table('server_settings')->update(['is_reachable' => true, 'is_usable' => true, 'wildcard_domain' => 'http://apps.test']);
    DB::table('additional_destinations')->delete();
    DB::table('instance_settings')->update(['is_dns_validation_enabled' => false]);
    DB::table('applications')->where('uuid', 'app-shop')->update(['build_pack' => 'dockercompose', 'compose_parsing_version' => '5', 'docker_compose_raw' => COMPOSE_FILE, 'fqdn' => null, 'custom_labels' => null,
        'git_repository' => 'https://git.test/acme/shop.git', 'git_branch' => 'main', 'git_commit_sha' => 'HEAD', 'base_directory' => '/', 'docker_compose_location' => '/docker-compose.yaml', ...$values]);
    DB::table('application_settings')->where('application_id', composeRow()->id)->update($settings);
}

function composeProxy(string $type): void
{
    DB::table('servers')->update(['proxy' => json_encode(['type' => $type, 'status' => 'running'])]);
}

function composeRow(): object
{
    return DB::table('applications')->where('uuid', 'app-shop')->first();
}

function composeVariable(string $key, ?string $value, array $more = []): void
{
    EnvironmentVariable::create(['key' => $key, 'value' => $value, 'is_preview' => false, 'is_buildtime' => true, 'resourceable_type' => Application::class, 'resourceable_id' => composeRow()->id, ...$more]);
}

/** The General form with the stored values of app-shop. */
function composeForm(array $changes = []): array
{
    $app = composeRow();
    $empty = array_fill_keys(['description', 'installCommand', 'buildCommand', 'startCommand', 'publishDirectory', 'portsMappings', 'customNetworkAliases', 'dockerfile', 'dockerfileLocation', 'dockerfileTargetBuild',
        'dockerRegistryImageName', 'dockerRegistryImageTag', 'dockerComposeCustomStartCommand', 'dockerComposeCustomBuildCommand', 'customLabels', 'customDockerRunOptions', 'customDockerBuildOptions', 'preDeploymentCommand',
        'preDeploymentCommandContainer', 'postDeploymentCommand', 'postDeploymentCommandContainer', 'customNginxConfiguration', 'httpBasicAuthUsername', 'httpBasicAuthPassword', 'ipAllowlist', 'watchPaths'], null);
    $off = array_fill_keys(['isHttpBasicAuthEnabled', 'isStatic', 'isSpa', 'isBuildServerEnabled', 'isPreserveRepositoryEnabled'], false);

    return [...$empty, ...$off, 'name' => $app->name, 'buildPack' => $app->build_pack, 'staticImage' => 'nginx:alpine', 'baseDirectory' => $app->base_directory, 'portsExposes' => $app->ports_exposes,
        'dockerComposeLocation' => $app->docker_compose_location, 'isContainerLabelEscapeEnabled' => true, 'isContainerLabelReadonlyEnabled' => true, 'httpBasicAuthHashAlgorithm' => 'bcrypt',
        'httpBasicAuthBcryptCost' => 10, 'httpBasicAuthArgon2idMemoryCost' => 65536, 'httpBasicAuthArgon2idTimeCost' => 4, ...$changes];
}

function composeAdvanced(array $changes = []): array
{
    $on = ['isGitSubmodulesEnabled', 'isGitLfsEnabled', 'isGitShallowCloneEnabled', 'isAutoDeployEnabled', 'isAutoCancelQueuedDeploymentsEnabled', 'isGzipEnabled', 'isStripprefixEnabled', 'injectBuildArgsToDockerfile', 'includeNetworkHostsInBuild', 'isForceHttpsEnabled', 'isConsistentContainerNameEnabled'];
    $off = ['isAutoCancelBuildingDeploymentsEnabled', 'isLogDrainEnabled', 'isGpuEnabled', 'isBuildServerEnabled', 'isRawComposeDeploymentEnabled', 'isConnectToDockerNetworkEnabled', 'disableBuildCache', 'includeSourceCommitInBuild'];

    return [...array_fill_keys($on, true), ...array_fill_keys($off, false), 'gpuDriver' => 'nvidia', 'gpuCount' => null, 'gpuDeviceIds' => null, 'gpuOptions' => null, 'customInternalName' => null, 'customContainerNamePrefix' => null, 'stopGracePeriod' => '', 'maxRestartCount' => 10, ...$changes];
}

/**
 * Sends form requests of the General section and compares both runtimes. $check gets the replies, the application and the SSH scripts of Go.
 *
 * @param  list<array{0: string, 1?: array<string, mixed>, 2?: array<string, mixed>}>  $requests  the action, the changed fields, and the values next to the form
 */
function composeRequests(string $user, array $requests, Closure $check, ?Closure $prepare = null, array $ssh = [], bool $refused = false): void
{
    $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $requests, $prepare, $ssh, $refused): array {
        $prepare === null ? composeShop() : $prepare();
        $browser->onlyRefusals($refused)->login($user);
        $browser->visit(COMPOSE_APP);
        $browser->outside($ssh);
        $replies = array_map(fn (array $request): object => composePost($browser, '/general'.$request[0], ['form' => composeForm($request[1] ?? []), ...$request[2] ?? []]), $requests);
        $scripts = json_encode($lab->world->transcript()['ssh'], JSON_UNESCAPED_SLASHES);
        $browser->visit(COMPOSE_APP);

        return [$replies, composeRow(), $scripts];
    });
    $check(...$seen);
}

function composeToast(object $reply, int $index = 0): string
{
    $toast = $reply->body->toasts[$index] ?? null;

    return $toast === null ? "no toast, status $reply->status" : "$toast->type: $toast->description";
}

describe('compose general page', function () {
    it('shows a Compose application', function (string $user, Closure $prepare, Closure $check) {
        $page = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $prepare) {
            $prepare();
            $browser->login($user);
            $browser->get(COMPOSE_APP.'?ui=svelte');

            return $browser->visit(COMPOSE_APP)->page()->props->sectionProps;
        });
        $check($page);
    })->with([
        'owner' => ['owner', fn () => composeShop(['fqdn' => 'https://old.test', 'docker_compose_domains' => '{"web-app":{"domain":"https://a.test, https://b.test:8080"},"worker":{"domain":""},"x":{"domain":"https://c.test"}}']),
            fn (object $page) => expect($page->form->dockerCompose)->toContain('container_name: ')->and($page->mountToasts)->toBe([])
                ->and($page->publicAccess)->toEqual((object) ['primaryDomain' => 'https://a.test', 'domainCount' => 3])->and(DB::table('environment_variables')->pluck('key')->all())->toContain('MODE')],
        'member' => ['member', fn () => composeShop(['docker_compose_custom_build_command' => 'docker compose build']),
            fn (object $page) => expect($page->form->dockerComposeRaw)->toBeNull()->and($page->form->dockerCompose)->toBeNull()->and($page->composeBuildCommandPreview)->toBe('')],
        'member with a read grant' => ['granted', fn () => composeShop(), fn (object $page) => expect($page->canUpdate)->toBeFalse()->and($page->form->dockerComposeRaw)->toBeNull()],
        'member with a write grant' => ['granted', function () {
            composeShop();
            DB::table('team_user')->where('user_id', DB::table('users')->where('name', 'granted')->value('id'))->update(['access' => json_encode([['scope' => 'resource', 'uuid' => 'app-shop', 'levels' => ['write']]])]);
        }, fn (object $page) => expect($page->canUpdate)->toBeTrue()->and($page->form->dockerComposeRaw)->toBe(COMPOSE_FILE)],
        'commands' => ['owner', function () {
            composeShop(['base_directory' => '/stack/', 'docker_compose_custom_build_command' => 'docker  compose build --pull', 'docker_compose_custom_start_command' => 'docker compose -f x.yaml up -d'], ['use_build_secrets' => false]);
            composeVariable('B_ARG', 'x');
            composeVariable('A_ARG', 'y');
            composeVariable('RUNTIME', 'z', ['is_buildtime' => false]);
        }, fn (object $page) => expect($page->composeBuildCommandPreview)->toBe("docker compose -f ./stack/docker-compose.yaml --env-file /artifacts/build-time.env build --build-arg 'NIXPACKS_NODE_VERSION' --build-arg 'B_ARG' --build-arg 'A_ARG' --build-arg 'SERVICE_FQDN_WEB' --build-arg 'SERVICE_FQDN_WEB_80' --build-arg 'MODE' --pull")
            ->and($page->composeStartCommandPreview)->toBe('docker compose --env-file {workdir}/.env -f x.yaml up -d')],
        'commands with build secrets' => ['owner', function () {
            composeShop(['docker_compose_custom_build_command' => 'docker compose --file=a.yaml --env-file .env build'], ['use_build_secrets' => true]);
            composeVariable('A_ARG', 'y');
        }, fn (object $page) => expect($page->composeBuildCommandPreview)->toBe('docker compose --file=a.yaml --env-file .env build')],
        'commands of another build pack' => ['owner', fn () => composeShop(['build_pack' => 'dockerfile', 'docker_compose_raw' => null, 'docker_compose_custom_build_command' => 'make', 'docker_compose_custom_start_command' => 'docker compose up']),
            fn (object $page) => expect($page->composeBuildCommandPreview)->toBe('make')->and($page->composeStartCommandPreview)->toBe('docker compose -f ./docker-compose.yaml --env-file {workdir}/.env up')],
        'no file yet' => ['owner', fn () => composeShop(['docker_compose_raw' => null]), fn (object $page) => expect($page->mountToasts)->toBe([])->and($page->form->dockerCompose)->toBeNull()],
        'a file that is not YAML' => ['owner', fn () => composeShop(['docker_compose_raw' => COMPOSE_BROKEN]), fn (object $page) => expect($page->form->dockerComposeRaw)->toBe(COMPOSE_BROKEN)],
        'a file that Coolify refuses' => ['owner', fn () => composeShop(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - '/a`x`:/data'\n"]),
            fn (object $page) => expect($page->mountToasts[0]->type)->toBe('error')->and($page->mountToasts[0]->description)->not->toBe('')],
        'locked values' => ['owner', function () {
            composeShop(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    environment:\n      TOKEN: hidden-value-1\n"]);
            composeVariable('TOKEN', 'hidden-value-1', ['is_shown_once' => true]);
        }, fn (object $page) => expect($page->form->dockerCompose)->not->toContain('hidden-value-1')],
        'a file of another build pack' => ['owner', fn () => composeShop(['build_pack' => 'nixpacks']), fn (object $page) => expect($page->form->dockerCompose)->toContain('container_name: ')],
        'labels are made' => ['owner', function () {
            composeShop();
            composeProxy('TRAEFIK');
        }, fn (object $page) => expect(composeRow()->custom_labels)->not->toBeNull()],
        'labels that are not text' => ['owner', function () {
            composeShop(['build_pack' => 'dockerfile', 'docker_compose_raw' => null, 'fqdn' => 'https://shop.test', 'custom_labels' => base64_encode("\xff\xfe\xfd")]);
            composeProxy('TRAEFIK');
        }, fn (object $page) => expect($page->form->customLabels)->toContain('traefik.enable=true')],
        'labels of a Compose application that are not text' => ['owner', fn () => composeShop(['custom_labels' => base64_encode("\xff\xfe\xfd")]), fn (object $page) => expect(base64_decode(composeRow()->custom_labels))->not->toContain("\xff")],
    ]);

    it('does not repeat the error of the file on a partial reload', function () {
        $page = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            composeShop(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - '/a`x`:/data'\n"]);
            $browser->login('owner');

            return $browser->visit(COMPOSE_APP, ['X-Inertia-Partial-Data' => 'sectionProps', 'X-Inertia-Partial-Component' => 'Resource/Configuration'])->page()->props->sectionProps;
        });
        expect($page->mountToasts)->toBe([]);
    });
});

describe('compose general form', function () {
    it('saves', function (string $user, array $requests, Closure $check, ?Closure $prepare = null, bool $refused = false) {
        composeRequests($user, $requests, $check, $prepare, refused: $refused);
    })->with([
        'texts and commands' => ['owner', [['', ['name' => 'Stack', 'dockerComposeCustomBuildCommand' => 'docker compose build', 'dockerComposeCustomStartCommand' => 'docker compose up -d']]],
            fn (array $replies, object $app) => expect(composeToast($replies[0]))->toBe('success: Application settings updated!')->and($app->name)->toBe('Stack')->and($app->docker_compose_custom_build_command)->toBe('docker compose build')
                ->and($app->docker_compose_domains)->toBe('[]')->and($replies[0]->body->networkingSaved)->toBeTrue()],
        'the domains get the names of the services' => ['owner', [['']], fn (array $replies, object $app) => expect(composeToast($replies[0]))->toBe('success: Application settings updated!')
            ->and(json_decode($app->docker_compose_domains, true))->toBe(['web-app' => ['domain' => 'https://a.test,https://b.test:8080'], 'gone' => ['domain' => null]])
                // The parser of version 4 gives the application a domain of the server.
            ->and($app->fqdn)->toBe(getenv('LARAVEL_GO_COMPOSE_VERSION') === '4' ? 'http://app-shop.apps.test' : null),
            fn () => composeShop(['fqdn' => 'https://old.test', 'docker_compose_domains' => '{"web_app":{"domain":"HTTPS://A.test , https://b.test:8080"},"web-app":{"domain":""},"gone":{"domain":""}}'])],
        'without the right' => ['member', [['', ['name' => 'Other']], ['/instant-save'], ['/build-pack'], ['/reset-labels'], ['/load-compose']],
            fn (array $replies) => expect(array_column($replies, 'status'))->toBe([403, 403, 403, 403, 403]), null, true],
        'with a read grant' => ['granted', [['', ['name' => 'Other']], ['/load-compose']], fn (array $replies) => expect(array_column($replies, 'status'))->toBe([403, 403]), null, true],
        'with a write grant' => ['granted', [['', ['name' => 'Granted']]], fn (array $replies, object $app) => expect($app->name)->toBe('Granted'), function () {
            composeShop();
            DB::table('team_user')->where('user_id', DB::table('users')->where('name', 'granted')->value('id'))->update(['access' => json_encode([['scope' => 'resource', 'uuid' => 'app-shop', 'levels' => ['write']]])]);
        }],
        'managed by a file' => ['owner', [['', ['name' => 'Other']], ['/load-compose']], fn (array $replies, object $app) => expect($app->name)->not->toBe('Other'), function () {
            composeShop(['config_key' => 'shop']);
            DB::table('environment_config_links')->insert(['uuid' => 'link-compose', 'environment_id' => composeRow()->environment_id, 'mode' => 'git', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
        }, true],
        'invalid values' => ['owner', [['', ['dockerComposeCustomBuildCommand' => 'a; b']], ['', ['dockerComposeCustomStartCommand' => '`x`']], ['', ['dockerComposeLocation' => 'x y']], ['', ['baseDirectory' => 'x', 'dockerComposeLocation' => '../x']], ['/instant-save', ['dockerComposeLocation' => '$x']], ['/build-pack', ['buildPack' => null]]],
            function (array $replies) {
                expect(composeToast($replies[0]))->toContain('error: The Docker Compose build command contains invalid characters.')->and(composeToast($replies[1]))->toContain('error: The Docker Compose start command');
                foreach ($replies as $reply) {
                    expect(composeToast($reply))->toStartWith('error: ');
                }
            }, null, true],
        'a stored domain that is wrong' => ['owner', [['']], fn (array $replies) => expect(composeToast($replies[0]))->toBe('error: Invalid URL: not a url'), fn () => composeShop(['docker_compose_domains' => '{"web-app":{"domain":"not a url"}}']), true],
        'a stored domain without an entry' => ['owner', [['']], fn (array $replies) => expect(composeToast($replies[0]))->toStartWith('error: '), fn () => composeShop(['docker_compose_domains' => '{"web-app":"https://a.test"}']), true],
        'a file that is not valid' => ['owner', [['', ['name' => 'Saved']], ['/reset-labels']], fn (array $replies, object $app) => expect($app->name)->toBe('Saved'), fn () => composeShop(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - '/a`x`:/data'\n"]), true],
        'a domain in use' => ['owner', [['', ['name' => 'Taken']], ['', ['name' => 'Taken'], ['forceSaveDomains' => true]]],
            fn (array $replies, object $app) => expect($replies[0]->body->domainConflicts[0]->domain)->toBe('http://coolify-twin.test')->and($replies[0]->body->networkingSaved)->toBeFalse()->and($replies[1]->body->networkingSaved)->toBeTrue()
                ->and(json_decode($app->docker_compose_domains, true))->toBe(['web-app' => ['domain' => 'http://coolify-twin.test']]), function () {
                    composeShop(['docker_compose_domains' => '{"web_app":{"domain":"http://coolify-twin.test"}}']);
                    $other = Application::firstWhere('uuid', 'app-shop')->replicate(['additional_servers_count', 'additional_networks_count']);
                    $other->forceFill(['uuid' => 'app-twin', 'name' => 'Twin <b>', 'docker_compose_domains' => '{"web":{"domain":"http://coolify-twin.test"}}'])->saveQuietly();
                }],
        'a domain that DNS does not know' => ['owner', [['']], fn (array $replies) => expect($replies[0]->body->toasts[0]->title)->toBe('Validating DNS failed.')->and($replies[0]->body->networkingSaved)->toBeTrue(), function () {
            composeShop(['docker_compose_domains' => '{"web_app":{"domain":"https://a.test,https://b.test"}}']);
            DB::table('instance_settings')->update(['is_dns_validation_enabled' => true, 'custom_dns_servers' => '127.0.0.1']);
            DB::table('servers')->update(['ip' => '203.0.113.7']);
        }],
        'labels' => ['owner', [['/reset-labels'], ['', ['portsExposes' => '3000']], ['/instant-save', ['isContainerLabelEscapeEnabled' => false]]], fn (array $replies, object $app) => expect($app->custom_labels)->not->toBeNull()->and($app->ports_exposes)->toBe('3000')
            ->and(composeToast($replies[2]))->toBe('success: Settings saved.'), function () {
                composeShop(['docker_compose_domains' => '{"web-app":{"domain":"https://a.test"}}']);
                composeProxy('TRAEFIK');
            }],
        'own labels' => ['owner', [['/instant-save', ['isContainerLabelReadonlyEnabled' => true]]], fn (array $replies) => expect($replies[0]->body->labelHostsLostOnManagedLabels)->toBe([])->and($replies[0]->body->form->isContainerLabelReadonlyEnabled)->toBeTrue(), function () {
            composeShop(['custom_labels' => base64_encode('traefik.http.routers.x.rule=Host(`lost.test`)')], ['is_container_label_readonly_enabled' => false]);
            composeProxy('TRAEFIK');
        }],
        'to another build pack' => ['owner', [['/build-pack', ['buildPack' => 'nixpacks']]], fn (array $replies, object $app) => expect($app->build_pack)->toBe('nixpacks')->and($app->docker_compose_raw)->toBeNull()->and($app->docker_compose_domains)->toBeNull()
            ->and($replies[0]->body->form->buildPack)->toBe('nixpacks')->and(DB::table('environment_variables')->where('key', 'like', 'SERVICE_FQDN_%')->count())->toBe(0),
            fn () => composeShop(['docker_compose_domains' => '{"web-app":{"domain":"https://a.test"}}'])],
        'to a static site' => ['owner', [['/build-pack', ['buildPack' => 'static']]], fn (array $replies, object $app) => expect($app->build_pack)->toBe('static')->and($app->ports_exposes)->toBe('80')->and($app->docker_compose_raw)->toBeNull(), function () {
            composeShop();
            composeProxy('TRAEFIK');
        }],
        'to a Dockerfile' => ['owner', [['', ['buildPack' => 'dockerfile']]], fn (array $replies, object $app) => expect($app->build_pack)->toBe('dockerfile')->and($app->docker_compose_raw)->toBeNull()],
        'from another build pack' => ['owner', [['/build-pack', ['buildPack' => 'dockercompose']]], fn (array $replies, object $app) => expect($app->build_pack)->toBe('dockercompose')->and($app->docker_compose_location)->toBe('/docker-compose.yaml')
            ->and(composeToast($replies[0]))->toBe('success: Application settings updated!'), fn () => composeShop(['build_pack' => 'nixpacks', 'docker_compose_raw' => null, 'fqdn' => 'https://shop.test'], ['is_static' => true])],
        'an IP allowlist' => ['owner', [['', ['ipAllowlist' => '10.0.0.0/8, 1.1.1.1']]], fn (array $replies, object $app) => expect($app->ip_allowlist)->toBe('10.0.0.0/8,1.1.1.1')->and($app->docker_compose)->toContain('ipallowlist.sourcerange=10.0.0.0/8,1.1.1.1'), function () {
            composeShop(['docker_compose_domains' => '{"web-app":{"domain":"https://a.test"}}']);
            composeProxy('TRAEFIK');
        }],
        'access settings of a raw deployment' => ['owner', [['', ['ipAllowlist' => '1.1.1.1']], ['/instant-save', ['isHttpBasicAuthEnabled' => true, 'ipAllowlist' => '1.1.1.1']], ['', ['name' => 'Raw']]],
            fn (array $replies, object $app) => expect(composeToast($replies[0]))->toStartWith('error: The IP allowlist cannot be used for a raw Docker Compose deployment')->and(composeToast($replies[1]))->toStartWith('error: HTTP basic authentication cannot be used')
                ->and($app->ip_allowlist)->toBeNull()->and($app->is_http_basic_auth_enabled)->toBeFalse()->and($app->name)->toBe('Raw'), fn () => composeShop([], ['is_raw_compose_deployment_enabled' => true])],
        'to Compose with access settings that it cannot have' => ['owner', [['/build-pack', ['buildPack' => 'dockercompose', 'ipAllowlist' => '1.1.1.1']]], fn (array $replies, object $app) => expect(composeToast($replies[0]))->toStartWith('error: The IP allowlist cannot be used')->and($app->build_pack)->toBe('nixpacks'),
            fn () => composeShop(['build_pack' => 'nixpacks', 'docker_compose_raw' => null, 'ip_allowlist' => '1.1.1.1'], ['is_raw_compose_deployment_enabled' => true]), true],
        'credentials that are empty' => ['owner', [['', ['isHttpBasicAuthEnabled' => true, 'httpBasicAuthPassword' => 'secret']], ['', ['isHttpBasicAuthEnabled' => true, 'httpBasicAuthUsername' => 'me', 'httpBasicAuthPassword' => '']], ['/instant-save', ['isHttpBasicAuthEnabled' => false]]],
            fn (array $replies, object $app) => expect(composeToast($replies[0]))->toBe('error: The Username field is required for HTTP basic authentication.')->and(composeToast($replies[1]))->toBe('error: The Password field is required for HTTP basic authentication.')
                ->and($app->is_http_basic_auth_enabled)->toBeFalse(), fn () => composeShop(['is_http_basic_auth_enabled' => true, 'http_basic_auth_username' => 'me', 'http_basic_auth_password' => encrypt('secret', false)])],
        'a long build target' => ['owner', [['', ['name' => 'Long', 'dockerfileTargetBuild' => str_repeat('a', 100)]]], fn (array $replies, object $app) => expect($app->name)->toBe('Long')],
    ]);

    it('loads the file from the repository', function (string $user, array $requests, array $ssh, Closure $check, ?Closure $prepare = null, bool $refused = false) {
        composeRequests($user, $requests, $check, $prepare ?? fn () => composeShop(['docker_compose_raw' => null]), $ssh, $refused);
    })->with(function () {
        $file = fn (string $source): array => ['match' => 'cat-file blob', 'stdout' => $source];
        $new = str_replace('worker', 'queue', COMPOSE_FILE);
        $fails = fn (string $error): array => ['match' => 'cat-file blob', 'stderr' => $error, 'exit_code' => 128];
        $moved = ['baseDirectory' => '/stack/', 'dockerComposeLocation' => '/prod.yaml'];
        $kept = fn (string $toast): Closure => fn (array $replies, object $app) => expect(composeToast($replies[0]))->toContain($toast)->and($app->base_directory)->toBe('/')->and($app->docker_compose_location)->toBe('/docker-compose.yaml');

        return [
            'reload' => ['owner', [['/load-compose']], [$file(COMPOSE_FILE)], fn (array $replies, object $app, string $scripts) => expect(composeToast($replies[0]))->toBe('success: Docker compose file loaded.')
                ->and($app->docker_compose_raw)->toBe(COMPOSE_FILE)->and($replies[0]->body->form->dockerComposeRaw)->toBe(COMPOSE_FILE)->and($scripts)->toContain('mkdir -m 700', 'rm -rf /tmp/')->not->toContain('sudo')],
            'reload as another SSH user' => ['owner', [['/load-compose']], [$file($new)], fn (array $replies, object $app, string $scripts) => expect($app->docker_compose_raw)->toBe($new)->and($scripts)->toContain('sudo mkdir -m 700'),
                fn () => composeShop(['docker_compose_domains' => '{"web-app":{"domain":"https://a.test"},"worker":{"domain":"https://w.test"}}'], sshUser: 'deploy')],
            'reload drops the domains of a service that is gone' => ['owner', [['/load-compose'], ['']], [$file($new)], fn (array $replies, object $app) => expect(json_decode($app->docker_compose_domains, true))->toBe(['web-app' => ['domain' => 'https://a.test']]),
                fn () => composeShop(['docker_compose_domains' => '{"web-app":{"domain":"https://a.test"},"worker":{"domain":"https://w.test"}}'])],
            'save with another place' => ['owner', [['', ['name' => 'Moved', ...$moved]]], [$file($new)], fn (array $replies, object $app, string $scripts) => expect(composeToast($replies[0]))->toBe('success: Application settings updated!')->and($app->name)->toBe('Moved')
                ->and([$app->base_directory, $app->docker_compose_location, $app->docker_compose_raw])->toBe(['/stack', '/prod.yaml', $new])->and($scripts)->toContain('stack/prod.yaml'), fn () => composeShop()],
            'build pack with another place' => ['owner', [['/build-pack', ['buildPack' => 'dockercompose', ...$moved]]], [$file($new)], fn (array $replies, object $app) => expect([$app->build_pack, $app->docker_compose_raw])->toBe(['dockercompose', $new]),
                fn () => composeShop(['build_pack' => 'nixpacks', 'docker_compose_raw' => null])],
            'save with a place that is not there' => ['owner', [['', ['name' => 'Moved', ...$moved]]], [$fails('No such file')], $kept('error: Docker Compose file not found at: /stack/prod.yaml (branch: main)'), fn () => composeShop(), true],
            'save with a repository that does not answer' => ['owner', [['', ['name' => 'Moved', ...$moved]]], [['match' => 'ls-remote', 'stderr' => 'fatal: could not read <b>', 'exit_code' => 128]], $kept('error: Failed to read Git source.'), fn () => composeShop(), true],
            'an empty file' => ['owner', [['/load-compose']], [$file('')], $kept('is empty.'), null, true],
            'a file that is not safe' => ['owner', [['/load-compose'], ['', $moved]], [$file("services:\n  web:\n    image: nginx\n    volumes:\n      - '/a`x`:/data'\n")], $kept('is not safe to use, so Coolify did not load it.'), null, true],
            'a file that is not YAML' => ['owner', [['/load-compose']], [$file(COMPOSE_BROKEN)], fn (array $replies) => expect(composeToast($replies[0]))->toStartWith('error: '), null, true],
            'a symbolic link' => ['owner', [['/load-compose']], [$fails('The Docker Compose file is a symbolic link.')], $kept('is a symbolic link.'), null, true],
            'a repository that is gone' => ['owner', [['/load-compose']], [$fails("fatal: repository 'https://git.test/acme/shop.git/' does not exist")], $kept('error: Repository does not exist.'), null, true],
        ];
    });

    it('loads the file from the heading', function (string $user, array $bodies, array $ssh, Closure $check, array $values = [], bool $refused = false) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $bodies, $ssh, $values, $refused): array {
            composeShop($values + ['docker_compose_raw' => null]);
            if (isset($values['config_key'])) {
                DB::table('environment_config_links')->insert(['uuid' => 'link-compose', 'environment_id' => composeRow()->environment_id, 'mode' => 'git', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            }
            $browser->onlyRefusals($refused)->login($user);
            $browser->visit(COMPOSE_APP);
            $browser->outside($ssh);
            $replies = array_map(fn (array $body): object => composeSend($browser, '/resources/layout/application/app-shop/actions/load-compose', $body), $bodies);

            return [$replies, composeRow(), json_encode($lab->world->transcript()['ssh'], JSON_UNESCAPED_SLASHES)];
        });
        $check(...$seen);
    })->with(function () {
        $file = fn (string $source): array => ['match' => 'cat-file blob', 'stdout' => $source];
        $shared = "services:\n  web:\n    image: nginx\n    environment:\n      - 'TOKEN={{team.TOKEN}}'";
        $loaded = fn (array $replies, object $app) => expect(composeToast($replies[0]))->toBe('success: Docker compose file loaded.')->and($replies[0]->body->reload)->toBeTrue()->and($app->docker_compose_raw)->toBe(COMPOSE_FILE);
        $nothing = fn (?string $source): Closure => fn (array $replies, object $app, string $scripts) => expect($replies[0]->body->toasts)->toBe([])->and($app->docker_compose_raw)->toBe($source)->and($scripts)->not->toContain('git ');

        return [
            'on request' => ['owner', [[]], [$file(COMPOSE_FILE)], $loaded],
            'over an older file' => ['owner', [[]], [$file(COMPOSE_FILE)], $loaded, ['docker_compose_raw' => "services:\n  old:\n    image: nginx\n"]],
            'when the page opens' => ['owner', [['on_page_open' => true], ['on_page_open' => true]], [$file(COMPOSE_FILE)], fn (array $replies, object $app) => [$loaded($replies, $app), expect($replies[1]->body->toasts)->toBe([])]],
            'not over an older file when the page opens' => ['owner', [['on_page_open' => true]], [], $nothing(COMPOSE_BROKEN), ['docker_compose_raw' => COMPOSE_BROKEN]],
            'not for another build pack when the page opens' => ['owner', [['on_page_open' => true]], [], $nothing(null), ['build_pack' => 'nixpacks']],
            'not for a managed application when the page opens' => ['owner', [['on_page_open' => true]], [], fn (array $replies, object $app) => expect($app->docker_compose_raw)->toBeNull(), ['config_key' => 'shop'], true],
            'a new shared variable on request' => ['owner', [[]], [$file($shared)], fn (array $replies, object $app) => expect(composeToast($replies[0]))->toStartWith('success: ')->and($app->docker_compose_raw)->toBe($shared)],
            'a new shared variable when the page opens' => ['owner', [['on_page_open' => true]], [$file($shared)], fn (array $replies, object $app) => expect(composeToast($replies[0]))->toStartWith('error: Coolify did not load the Docker Compose file at /docker-compose.yaml')->and($app->docker_compose_raw)->toBeNull(), [], true],
            'a file that is not there' => ['owner', [[]], [['match' => 'cat-file blob', 'stderr' => 'No such <b>file', 'exit_code' => 128]], fn (array $replies) => expect(composeToast($replies[0]))->toStartWith('error: ')->not->toContain('<b>'), [], true],
            'without the right' => ['member', [[]], [], fn (array $replies) => expect($replies[0]->status)->toBe(403), [], true],
        ];
    });

    it('checks the shared variables of the file in the team of the application', function (string $user, string $scope, bool $loads) {
        [$reply, $app] = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $scope, $loads): array {
            composeShop(['docker_compose_raw' => null]);
            shareVariables();
            $member = fn (string $team) => DB::table('team_user')->where('user_id', $lab->ids['users'][$user])->where('team_id', $lab->ids['teams'][$team]);
            if ($user === 'granted') {
                $member('bakery')->update(['access' => json_encode([['scope' => 'resource', 'uuid' => 'app-shop', 'levels' => ['write']]])]);
                DB::table('team_user')->insert(['user_id' => $lab->ids['users'][$user], 'team_id' => $lab->ids['teams']['garage'], 'role' => 'owner']);
            }
            $browser->onlyRefusals(! $loads)->login($user);
            // The page stays open while the user opens another team in another tab.
            $lab->writeSession($browser->sessionId(), [...$lab->rawSession($browser->sessionId()), 'currentTeam' => Team::find($lab->ids['teams']['garage'])]);
            $browser->outside([['match' => 'cat-file blob', 'stdout' => "services:\n  web:\n    image: nginx\n    environment:\n      - 'TOKEN={{{$scope}.ZED}}'"]]);

            return [composeSend($browser, '/resources/layout/application/app-shop/actions/load-compose', []), composeRow()];
        });
        if ($loads) {
            expect(composeToast($reply))->toStartWith('success: ')->and($app->docker_compose_raw)->toContain("$scope.ZED");
        } else {
            expect(composeToast($reply))->toContain("You cannot reference the shared variable $scope.ZED")->and($app->docker_compose_raw)->toBeNull();
        }
    })->with(['project as member with a grant' => ['granted', 'project', false], 'environment as member with a grant' => ['granted', 'environment', false], 'project as owner' => ['owner', 'project', true]]);

    it('hides the application of another team', function (string $user) {
        $status = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user) {
            composeShop();
            DB::table('team_user')->where('user_id', DB::table('users')->where('name', $user)->value('id'))->where('team_id', DB::table('teams')->where('name', 'Bakery')->value('id'))->delete();
            DB::table('users')->where('name', $user)->update(['current_team_id' => DB::table('teams')->where('name', 'Garage')->value('id')]);
            $browser->onlyRefusals()->login($user);

            return array_map(fn (string $action): int => composePost($browser, "/general$action", ['form' => composeForm()])->status, ['', '/load-compose', '/build-pack']);
        });
        expect($status)->toBe([404, 404, 404]);
    })->with(['owner', 'undecided']);
});

describe('compose advanced settings', function () {
    it('saves', function (string $user, string $action, array $bodies, Closure $check, ?Closure $prepare = null, bool $refused = false) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser, LaravelGoWebLab $lab) use ($user, $action, $bodies, $prepare, $refused): array {
            $prepare === null ? composeShop() : $prepare();
            $browser->onlyRefusals($refused)->login($user);
            $browser->visit(COMPOSE_APP.'/advanced');
            $replies = array_map(fn (array $body): object => composePost($browser, '/advanced', ['action' => $action, ...$body]), $bodies);
            $scripts = json_encode($lab->world->transcript()['ssh'], JSON_UNESCAPED_SLASHES);
            $browser->visit(COMPOSE_APP.'/advanced');

            return [$replies, DB::table('application_settings')->where('application_id', composeRow()->id)->first(), $scripts];
        });
        $check(...$seen);
    })->with([
        'switches' => ['owner', 'instantSave', [composeAdvanced(['isGzipEnabled' => false]), composeAdvanced(['isRawComposeDeploymentEnabled' => true])], fn (array $replies, object $settings) => expect(composeToast($replies[0]))->toBe('success: Settings saved.')
            ->and($settings->is_raw_compose_deployment_enabled)->toBeTrue()->and(composeRow()->docker_compose)->toContain('container_name: ')],
        'raw deployment' => ['owner', 'instantSave', [composeAdvanced(['isRawComposeDeploymentEnabled' => true]), composeAdvanced(['isRawComposeDeploymentEnabled' => true, 'isGzipEnabled' => false])],
            fn (array $replies, object $settings, string $scripts) => expect(composeToast($replies[1]))->toBe('success: Settings saved.')->and($scripts)->toContain('mkdir -p')->and($settings->is_gzip_enabled)->toBeFalse(),
            fn () => composeShop([], ['is_raw_compose_deployment_enabled' => true])],
        'raw deployment with an IP allowlist' => ['owner', 'instantSave', [composeAdvanced(['isRawComposeDeploymentEnabled' => true])], fn (array $replies, object $settings) => expect(composeToast($replies[0]))->toStartWith('error: Raw Compose deployment does not support')
            ->and($settings->is_raw_compose_deployment_enabled)->toBeFalse(), fn () => composeShop(['ip_allowlist' => '1.1.1.1']), true],
        'raw deployment as another SSH user' => ['owner', 'instantSave', [composeAdvanced(['isRawComposeDeploymentEnabled' => false])], fn (array $replies, object $settings, string $scripts) => expect($scripts)->toContain('sudo mkdir -p')->and($settings->is_raw_compose_deployment_enabled)->toBeFalse(),
            fn () => composeShop([], ['is_raw_compose_deployment_enabled' => true], 'deploy')],
        'a file that Coolify refuses' => ['owner', 'instantSave', [composeAdvanced(['isGzipEnabled' => false])], fn (array $replies, object $settings) => expect(composeToast($replies[0]))->toStartWith('error: ')->and($settings->is_gzip_enabled)->toBeTrue(),
            fn () => composeShop(['docker_compose_raw' => "services:\n  web:\n    image: nginx\n    volumes:\n      - '/a`x`:/data'\n"]), true],
        'raw deployment of a file that is not YAML' => ['owner', 'instantSave', [composeAdvanced()], fn (array $replies) => expect(composeToast($replies[0]))->toStartWith('error: '),
            fn () => composeShop(['docker_compose_raw' => COMPOSE_BROKEN], ['is_raw_compose_deployment_enabled' => true]), true],
        'member' => ['member', 'instantSave', [composeAdvanced()], fn (array $replies) => expect($replies[0]->status)->toBe(403), null, true],
        'GPU fields of other types' => ['owner', 'submit', [composeAdvanced(['gpuCount' => ['1']]), composeAdvanced(['gpuCount' => true]), composeAdvanced(['gpuCount' => 1.5]), composeAdvanced(['gpuDeviceIds' => 5]), composeAdvanced(['gpuDeviceIds' => ['5']]), composeAdvanced(['gpuOptions' => 5])],
            fn (array $replies) => expect(composeToast($replies[0]))->toContain('must be of type string, array given')->and(composeToast($replies[1]))->toBe('error: The gpu count field must be a string.')->and(composeToast($replies[4]))->toBe('error: The gpu device ids field must be a string.'), null, true],
        'names of other types' => ['owner', 'saveCustomName', [composeAdvanced(['customInternalName' => ['x']]), composeAdvanced(['customInternalName' => 12]), composeAdvanced(['customInternalName' => false]), composeAdvanced(['customInternalName' => true])],
            fn (array $replies, object $settings) => expect(composeToast($replies[0]))->toBe('error: Array to string conversion')->and($settings->custom_internal_name)->toBe('1')],
        'prefixes of other types' => ['owner', 'saveCustomNamePrefix', [composeAdvanced(['customContainerNamePrefix' => ['x']]), composeAdvanced(['customContainerNamePrefix' => 1.5]), composeAdvanced(['customContainerNamePrefix' => false])],
            fn (array $replies, object $settings) => expect(composeToast($replies[1]))->toBe('success: Container name prefix saved.')->and($settings->custom_container_name_prefix)->toBeNull()],
        'modes of other types' => ['owner', 'saveCertificateResolver', [['certificateResolverMode' => ['none']], ['certificateResolverMode' => 5], ['certificateResolverMode' => true], ['certificateResolverMode' => false]],
            fn (array $replies) => expect(composeToast($replies[0]))->toBe('error: Array to string conversion')->and(array_column($replies, 'status'))->toBe([200, 422, 422, 422]), null, true],
    ]);

    it('reads the GPUs', function (string $user, array $ssh, Closure $check, ?Closure $prepare = null, bool $refused = false) {
        $seen = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($user, $ssh, $prepare, $refused): array {
            composeShop();
            $prepare && $prepare();
            $browser->onlyRefusals($refused)->login($user);
            $browser->visit(COMPOSE_APP.'/advanced');
            $browser->outside($ssh);
            $reply = composePost($browser, '/advanced', ['action' => 'refreshGpus']);
            $browser->visit(COMPOSE_APP.'/advanced');

            return [$reply, json_decode((string) DB::table('servers')->where('name', 'Node 10')->value('server_metadata'))];
        });
        $check(...$seen);
    })->with(function () {
        $details = ['match' => 'PRETTY_NAME', 'stdout' => "---PRETTY_NAME---\nDebian 13\n---ARCH---\nx86_64\n---KERNEL---\n6.12\n---CPUS---\n8\n---MEMORY---\n1000\n---UPTIME_SINCE---\n2026-01-01 00:00:00\n---DOCKER---\n28.1.0\n---COMPOSE---\n2.35.0\n---GPUS---\n0, GPU-1, 24564, RTX 4090\n---NVIDIA_TOOLKIT---\n/usr/bin/nvidia-ctk"];
        $two = fn () => DB::table('additional_destinations')->insert(['application_id' => composeRow()->id, 'server_id' => DB::table('servers')->where('name', 'node 2')->value('id'), 'standalone_docker_id' => DB::table('standalone_dockers')->where('server_id', DB::table('servers')->where('name', 'node 2')->value('id'))->value('id'), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);

        return [
            'owner' => ['owner', [$details], fn (object $reply, ?object $metadata) => expect(composeToast($reply))->toBe('success: GPUs refreshed.')->and($metadata->gpus[0]->name)->toBe('RTX 4090')->and($metadata->nvidia_container_toolkit)->toBeTrue()],
            'as another SSH user' => ['owner', [$details], fn (object $reply, ?object $metadata) => expect($metadata->gpus)->toHaveCount(1), fn () => DB::table('servers')->update(['user' => 'deploy'])],
            'two servers' => ['owner', [$details], fn (object $reply) => expect(composeToast($reply))->toBe('success: GPUs refreshed.'), $two],
            'a server without an answer' => ['owner', [['match' => 'PRETTY_NAME', 'stderr' => 'no', 'exit_code' => 1]], fn (object $reply) => expect(composeToast($reply))->toBe('error: Could not collect GPUs from Node 10. Check the application logs for the remote command output.'), null, true],
            'a server that is not reachable' => ['owner', [], fn (object $reply) => expect(composeToast($reply))->toBe('error: Validate the server connection before you refresh GPUs.'), fn () => DB::table('server_settings')->update(['is_reachable' => false]), true],
            'member' => ['member', [], fn (object $reply) => expect($reply->status)->toBe(403), null, true],
            'member with a grant' => ['granted', [], fn (object $reply) => expect($reply->status)->toBe(403), null, true],
        ];
    });
});

/** Two scans of a deployment of app-shop. The most urgent action is the update of nginx to 1.28. */
function composeBlockedScans(int $deployment): void
{
    $scan = ['status' => 'completed', 'resource_type' => Application::class, 'resource_id' => composeRow()->id, 'deployment_queue_id' => $deployment, 'server_id' => DB::table('servers')->where('name', 'Node 10')->value('id'), 'summary' => json_encode(['eol_distro' => null, 'truncated' => false]), 'grype_db_built_at' => '2026-01-01 00:00:00', 'scanned_at' => '2026-01-01 00:00:00', 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01'];
    $finding = fn (string $id, string $severity, string $package): array => ['id' => $id, 'aliases' => [], 'severity' => $severity, 'package' => $package, 'version' => '1.0', 'type' => 'deb', 'fixedIn' => '1.1', 'fixState' => 'fixed', 'kev' => false, 'epss' => 0.01,
        'risk' => 5.5, 'summary' => 'Flaw', 'cvssScore' => 7.5, 'title' => 'Flaw', 'displayId' => $id];
    $newer = fn (string $image, string $fixed): string => json_encode(['status' => 'ok', 'checked_at' => '2026-01-01T00:00:00+00:00', 'error' => null, 'entries' => [
        ['ref' => $image, 'digest' => 'sha256:'.str_repeat('c', 64), 'kind' => 'line', 'better' => true, 'fixed_ids' => [$fixed], 'added' => 0, 'eol' => null, 'scanned_at' => '2026-01-01T00:00:00+00:00']]]);
    DB::table('image_scans')->insert([
        [...$scan, 'uuid' => 'scan-one', 'image_ref' => 'busybox:1.36', 'image_id' => 'sha256:one', 'candidates' => $newer('busybox:1.37', 'CVE-2026-1'), 'findings' => json_encode([$finding('CVE-2026-1', 'medium', 'zlib')])],
        [...$scan, 'uuid' => 'scan-two', 'image_ref' => 'nginx:1.27', 'image_id' => 'sha256:two', 'candidates' => $newer('nginx:1.28', 'CVE-2026-2'), 'findings' => json_encode([$finding('CVE-2026-2', 'critical', 'openssl')])],
    ]);
}

describe('compose application state', function () {
    it('shows the action of a blocked image that stored none', function (Closure $prepare, Closure $check) {
        $gate = inBothRuntimes(function (LaravelGoWebBrowser $browser) use ($prepare) {
            composeShop([], ['is_image_scan_enabled' => true]);
            DB::table('application_deployment_queues')->insert(['id' => 5, 'application_id' => (string) composeRow()->id, 'deployment_uuid' => 'deployment-blocked', 'status' => 'failed', 'pull_request_id' => 0, 'scan_gate_result' => json_encode(['blocked' => true, 'headline' => 'Blocked']), 'created_at' => '2026-01-01', 'updated_at' => '2026-01-01']);
            $prepare();
            $browser->login('owner');

            return $browser->visit(COMPOSE_APP.'/tags')->page()->props->layout->live->imageScanGate ?? null;
        });
        $check($gate);
    })->with([
        'without a scan' => [fn () => null, fn (?object $gate) => expect($gate->action)->toBeNull()->and($gate->result->headline)->toBe('Blocked')],
        'with scans' => [fn () => composeBlockedScans(5), fn (?object $gate) => expect($gate->action)->toBe('Update to 1.28.')],
    ]);

    it('writes the missing URL of a service into its variable', function () {
        [$links, $value] = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            composeShop();
            $service = Service::firstWhere('uuid', 'service-shop');
            ServiceApplication::create(['name' => 'minio', 'image' => 'minio/minio:latest', 'service_id' => $service->id]);
            DB::table('services')->update(['docker_compose_raw' => "services:\n  minio:\n    image: 'minio/minio:latest'\n"]);
            foreach (['MINIO_BROWSER_REDIRECT_URL' => null, 'MINIO_SERVER_URL' => 'https://s3.test'] as $key => $value) {
                EnvironmentVariable::create(['key' => $key, 'value' => $value, 'is_preview' => false, 'resourceable_type' => Service::class, 'resourceable_id' => $service->id]);
            }
            $browser->login('owner');
            $page = $browser->visit(COMPOSE_SERVICE.'/tags')->page();

            return [json_encode($page->props->layout, JSON_UNESCAPED_SLASHES), EnvironmentVariable::firstWhere('key', 'MINIO_BROWSER_REDIRECT_URL')->value];
        });
        expect($value)->toMatch('~^https://console-[a-z0-9]{24}\.apps\.test$~')->and($links)->toContain($value);
    });

    it('answers for a maintenance page that is not text', function () {
        inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            composeShop();
            $browser->onlyRefusals()->login('owner');
            foreach ([['x'], 5, true] as $value) {
                composePost($browser, '/maintenance', ['maintenancePage' => $value]);
            }
        });
    });

    it('fails for an application without a destination', function () {
        $status = inBothRuntimes(function (LaravelGoWebBrowser $browser) {
            composeShop();
            $browser->onlyRefusals()->login('owner');
            DB::table('applications')->where('uuid', 'app-shop')->update(['destination_id' => 99999]);

            return [$browser->visit(COMPOSE_APP)->status, composePost($browser, '/advanced', ['action' => 'instantSave', ...composeAdvanced(['isLogDrainEnabled' => true])])->status];
        });
        expect($status)->toBe([500, 200]);
    });
});
