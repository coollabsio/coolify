<?php

use App\Actions\Server\InstallDocker;
use App\Actions\Server\InstallPrerequisites;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Support\RemoteProcessCommand;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Queue;
use Tests\TestCase;

uses(TestCase::class, RefreshDatabase::class);

const AMAZON_LINUX_2023_OS_RELEASE = "NAME=\"Amazon Linux\"\nVERSION=\"2023\"\nID=\"amzn\"\nID_LIKE=\"fedora\"\nVERSION_ID=\"2023\"\n";

function amazonLinuxServer(string $user = 'root'): Server
{
    config()->set('cache.default', 'array');
    config()->set('constants.ssh.mux_enabled', false);
    Queue::fake();
    fakeRemoteProcesses(['*cat /etc/os-release*' => Process::result(AMAZON_LINUX_2023_OS_RELEASE)]);

    $team = Team::factory()->create();
    $privateKey = PrivateKey::factory()->create(['team_id' => $team->id]);

    return Server::factory()->create(['team_id' => $team->id, 'private_key_id' => $privateKey->id, 'user' => $user]);
}

it('supports Amazon Linux 2023 as part of the rhel family', function () {
    expect((string) Server::supportedOsFromOsRelease(AMAZON_LINUX_2023_OS_RELEASE))->toBe('centos fedora rhel ol rocky amzn almalinux');
});

it('install script handles amazon linux prerequisites', function () {
    $installScript = file_get_contents(dirname(__DIR__, 2).'/scripts/install.sh');

    expect($installScript)
        ->toContain('"amzn"')
        ->toContain('dnf install -y findutils')
        ->toContain('dnf install -y wget git jq openssl');
});

it('install script handles amazon linux docker installation separately from rhel', function () {
    $installScript = file_get_contents(dirname(__DIR__, 2).'/scripts/install.sh');

    expect($installScript)
        ->toContain('"amzn")')
        ->toContain('dnf install docker -y');
});

it('installs findutils (xargs) once when it installs prerequisites on amazon linux', function (string $user, string $prefix) {
    $command = (string) RemoteProcessCommand::read(InstallPrerequisites::run(amazonLinuxServer($user)));

    expect(substr_count($command, "command -v xargs >/dev/null || {$prefix}dnf install -y findutils"))->toBe(1);
})->with([
    'root' => ['root', ''],
    'non-root' => ['ubuntu', 'sudo '],
]);

it('installs docker from the amazon linux package, picked by the distro ID at runtime', function (string $user, string $sudo) {
    $command = (string) RemoteProcessCommand::read(InstallDocker::run(amazonLinuxServer($user)));

    expect($command)->toContain("\n{$sudo}sh -c 'if (. /etc/os-release && [ \"\$ID\" = \"amzn\" ]); then dnf install -y docker && ")
        ->and($command)->toContain('; else curl -fsSL https://get.docker.com | sh || (dnf config-manager');
})->with([
    'root' => ['root', ''],
    'non-root' => ['ubuntu', 'sudo '],
]);
