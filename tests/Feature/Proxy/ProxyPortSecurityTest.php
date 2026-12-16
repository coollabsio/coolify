<?php

use App\Actions\Proxy\CheckProxy;
use App\Actions\Proxy\SaveProxyConfiguration;
use App\Enums\ProxyTypes;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\Factory;
use Illuminate\Support\Facades\Process;
use Illuminate\Validation\ValidationException;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Process::fake();

    $this->server = Server::factory()->create(['team_id' => Team::factory()]);
    $this->server->settings()->update([
        'is_reachable' => true,
        'is_usable' => true,
        'force_disabled' => false,
    ]);
    $this->server->proxy->type = ProxyTypes::TRAEFIK->value;
    $this->server->proxy->status = 'exited';
    $this->server->save();
    $this->server->refresh();
});

it('rejects a malicious configuration before database or remote writes', function () {
    $originalProxy = $this->server->proxy->toArray();
    $configuration = "services:\n  traefik:\n    ports:\n      - '`id>/tmp/pwned`:443'\n";

    expect(fn () => SaveProxyConfiguration::run($this->server, $configuration))
        ->toThrow(ValidationException::class);

    expect($this->server->fresh()->proxy->toArray())->toBe($originalProxy);
    Process::assertNothingRan();
});

it('does not execute remote commands for a malformed legacy stored port', function () {
    $this->server->proxy->last_saved_proxy_configuration = "services:\n  traefik:\n    image: traefik:v3.7\n    ports:\n      - '$(id):80'\n";
    $this->server->save();

    expect(CheckProxy::run($this->server))->toBeFalse();
    Process::assertDidntRun(fn ($process): bool => str_contains((string) $process->command, '$(id)'));
});

it('refreshes the status of a running proxy even when its stored configuration is invalid', function () {
    Process::fake([
        '*' => Process::result(output: json_encode(['State' => ['Status' => 'running']])),
    ]);
    $this->server->private_key_id = PrivateKey::factory()->create(['team_id' => $this->server->team_id])->id;
    $this->server->proxy->last_saved_proxy_configuration = "services:\n  traefik:\n    image: traefik:v3.7\n    ports:\n      - '$(id):80'\n";
    $this->server->save();

    expect(CheckProxy::run($this->server->fresh()))->toBeFalse()
        ->and($this->server->fresh()->proxy->status)->toBe('running');
});

it('builds port checks only from normalized integer ports', function () {
    $method = new ReflectionMethod(CheckProxy::class, 'buildPortCheckScript');
    $script = $method->invoke(new CheckProxy, 443, 'coolify-proxy');

    expect($script)
        ->toContain("grep -q '\"443/tcp\"'")
        ->toContain("sport = ':443'")
        ->toContain(':01BB [0-9A-F]+:[0-9A-F]+ 0A ')
        ->not->toContain('$(', '`', ';id')
        ->and(fn () => $method->invoke(new CheckProxy, '80;id', 'coolify-proxy'))
        ->toThrow(TypeError::class);
});

it('checks a long list of proxy ports with a bounded number of short-lived SSH processes at a time', function () {
    $processes = new class extends Factory
    {
        public array $poolSizes = [];

        public function concurrently(callable $callback, ?callable $output = null)
        {
            return tap(parent::concurrently($callback, $output), fn ($results) => $this->poolSizes[] = $results->collect()->count());
        }
    };
    // Only port 20017, which is checked in the second batch, has another listener.
    Process::swap($processes->fake(fn ($process) => str_contains(remoteProcessScript($process), "sport = ':20017'") ? 'port_conflict|tcp LISTEN 0 4096 0.0.0.0:20017 0.0.0.0:*' : ''));
    $this->server->private_key_id = PrivateKey::factory()->create(['team_id' => $this->server->team_id])->id;
    $ports = implode('', array_map(fn (int $port): string => "      - '{$port}:{$port}'\n", range(20000, 20024)));
    $this->server->proxy->last_saved_proxy_configuration = "services:\n  traefik:\n    image: traefik:v3.7\n    ports:\n".$ports;
    $this->server->save();

    expect(fn () => CheckProxy::run($this->server->fresh(), true))->toThrow(Exception::class, 'Port 20017 is in use.')
        ->and($processes->poolSizes)->toBe([10, 10, 5]);

    // A queue worker that is killed at its job timeout cannot stop its port checks, so each one carries its own timeout.
    Process::assertRanTimes(fn ($process) => str_starts_with($process->command, 'timeout 10 ssh ') && str_contains(remoteProcessScript($process), 'port_conflict'), 25);
});

it('keeps the timeout of a port check when a parallel check times out and the checks run one by one', function () {
    $processes = new class extends Factory
    {
        public function concurrently(callable $callback, ?callable $output = null)
        {
            throw new RuntimeException('The process exceeded the timeout of 15 seconds.');
        }
    };
    Process::swap($processes->fake());
    $this->server->private_key_id = PrivateKey::factory()->create(['team_id' => $this->server->team_id])->id;
    $this->server->proxy->last_saved_proxy_configuration = "services:\n  traefik:\n    image: traefik:v3.7\n    ports:\n      - '20000:20000'\n      - '20001:20001'\n";
    $this->server->save();

    expect(CheckProxy::run($this->server->fresh()))->toBeTrue();

    // A queue worker that is killed at its job timeout cannot stop these SSH processes, so each one ends by itself.
    Process::assertRan(fn ($process) => str_contains(remoteProcessScript($process), "sport = ':20001'"));
    $fallbackChecks = fn ($process) => str_contains(remoteProcessScript($process), ':2000') || str_contains(remoteProcessScript($process), 'docker ps -a --filter name=coolify-proxy');
    Process::assertNotRan(fn ($process) => $fallbackChecks($process) && ! str_starts_with((string) $process->command, 'timeout 10 ssh '));
});
