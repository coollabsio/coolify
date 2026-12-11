<?php

use App\Models\Server;
use App\Models\Team;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;

uses(RefreshDatabase::class);

it('discovers managed container networks regardless of container status', function () {
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);

    $commands = connectProxyToNetworks($server)->implode("\n");

    expect($commands)
        ->toContain('docker ps -a --filter label=coolify.managed=true')
        ->toContain('.NetworkSettings.Networks')
        ->toContain('docker network inspect "$network"')
        ->toContain('docker network connect "$network" coolify-proxy')
        ->not->toContain('docker network create');
});

it('skips Docker system networks during runtime reconciliation', function () {
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id]);

    $commands = connectProxyToNetworks($server)->implode("\n");

    expect($commands)
        ->toContain('"$network" = "bridge"')
        ->toContain('"$network" = "host"')
        ->toContain('"$network" = "none"')
        ->toContain('"$network" = "default"');
});

it('preserves runtime reconciliation loops for non-root SSH users', function () {
    $team = Team::factory()->create();
    $server = Server::factory()->create([
        'team_id' => $team->id,
        'user' => 'ubuntu',
    ]);

    $commands = collect(parseCommandsByLineForSudo(connectProxyToNetworks($server), $server))->implode("\n");

    expect($commands)
        ->toContain('$(sudo docker ps')
        ->toMatch('/sudo\s+docker inspect/')
        ->toMatch('/sudo\s+docker network inspect/')
        ->toMatch('/sudo\s+docker network connect/')
        ->not->toContain('sudo while')
        ->not->toContain('sudo done')
        ->not->toContain('sudo continue');
});

it('does not connect the proxy to a network labelled coolify.proxy.connect=false', function () {
    $server = Server::factory()->create(['team_id' => Team::factory()->create()->id]);

    $bin = sys_get_temp_dir().'/proxy-reconcile-'.uniqid();
    mkdir($bin);
    file_put_contents("{$bin}/docker", <<<'SH'
        #!/bin/sh
        case "$*" in
            "ps -a "*) echo c1 ;;
            "inspect c1 "*) printf 'app-net\ninternal-only\nbridge\n' ;;
            "network inspect --format "*internal-only) echo false ;;
            "network inspect --format "*) echo ;;
            "network inspect "*) exit 0 ;;
            "network connect "*) echo "$*" >> "$DOCKER_LOG" ;;
        esac
        SH);
    chmod("{$bin}/docker", 0755);

    $result = Process::path($bin)
        ->env(['PATH' => $bin.':'.getenv('PATH'), 'DOCKER_LOG' => "{$bin}/log"])
        ->input(connectProxyToNetworks($server)->implode("\n"))
        ->run('bash -se');

    expect($result->exitCode())->toBe(0)
        ->and(file("{$bin}/log", FILE_IGNORE_NEW_LINES))->toBe(['network connect --gw-priority -1 app-net coolify-proxy']);
});

it('connects the proxy to a network with a lower gateway priority and falls back for Docker before 28', function () {
    $server = Server::factory()->create([
        'team_id' => Team::factory()->create()->id,
        'user' => 'ubuntu',
    ]);

    $command = dockerProxyNetworkConnectCommand('clitest-net');

    expect($command)->toBe("docker network connect --gw-priority -1 'clitest-net' coolify-proxy >/dev/null 2>&1 || docker network connect 'clitest-net' coolify-proxy >/dev/null 2>&1 || true")
        ->and(parseCommandsByLineForSudo(collect([$command]), $server)[0])
        ->toBe("sudo docker network connect --gw-priority -1 'clitest-net' coolify-proxy >/dev/null 2>&1 || sudo docker network connect 'clitest-net' coolify-proxy >/dev/null 2>&1 || sudo true");
});
