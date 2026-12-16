<?php

use App\Models\PrivateKey;
use App\Models\Server;
use App\Services\DeployTriggers\AffectedRunner;
use App\Services\DeployTriggers\AffectedRunnerException;
use App\Services\DeployTriggers\Git\GitEvaluator;
use App\Services\DeployTriggers\Git\MirrorScript;
use App\Services\DeployTriggers\Git\SshMirrorGit;
use App\Services\DeployTriggers\GitAccess;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;

uses(RefreshDatabase::class);

beforeEach(function () {
    Storage::fake('ssh-mux');
    Cache::flush();
    $this->fixture = deployTriggerFixture();
    $this->server = $this->fixture['server'];
    $this->server->update(['private_key_id' => PrivateKey::factory()->create(['team_id' => $this->fixture['team']->id])->id]);
    Server::flushIdentityMap();
    $this->server->refresh();
    $this->processes = [];
});

function fakeMirrorProcesses(array &$processes, Closure $handler): void
{
    Process::fake(function (PendingProcess $process) use (&$processes, $handler) {
        $processes[] = $process;
        $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;

        return $handler($command, is_string($process->input) ? $process->input : '');
    });
}

function secretMirrorScript(SshMirrorGit $git): string
{
    $access = new GitAccess('https://github.com/acme/mono.git', config: ['url.https://x-access-token:SUPERSECRETTOKEN@github.com/.insteadOf=https://github.com/'], files: ['id_key' => "PRIVATE-KEY-MATERIAL\n"]);

    return (new MirrorScript($git, $access, 'key'))->blobs([str_repeat('a', 40)]);
}

/**
 * The server calls of SshMirrorGit::run(): one image pull, then one mirror container for each run.
 *
 * @return list<array{timeout: ?int, remote: string, stdin: string}>
 */
function expectedMirrorCalls(string $sudo, array $scripts): array
{
    $image = coolifyHelperImage().':'.getHelperVersion();
    $pull = "docker image inspect '{$image}' >/dev/null 2>&1 || timeout 600 docker pull '{$image}' >/dev/null";
    $calls = [[
        'timeout' => 660,
        'remote' => escapeshellarg('sh -c "if command -v bash >/dev/null 2>&1; then exec bash -se; else exec sh -se; fi"'),
        'stdin' => ($sudo === '' ? $pull : 'sudo '.str_replace('|| timeout', '|| sudo timeout', $pull))."\n",
    ]];
    foreach ($scripts as $script) {
        $calls[] = [
            'timeout' => 90,
            'remote' => escapeshellarg($sudo.'docker run --init --memory 2g --pids-limit 512 --label coolify.type=git-mirror --rm -i --network host'
                .' --tmpfs /run/coolify:rw,nosuid,nodev,noexec,size=512m -v coolify-git-mirrors:/mirrors --entrypoint sh '.escapeshellarg($image)
                .' -c '.escapeshellarg('umask 077; cat > /run/coolify/script && exec timeout 60 sh /run/coolify/script')),
            'stdin' => $script,
        ];
    }

    return $calls;
}

it('sends the script with its credentials only on stdin, to a container with a tmpfs', function () {
    fakeMirrorProcesses($this->processes, fn () => Process::result(output: "@@END\n"));
    $git = new SshMirrorGit($this->server);
    $script = secretMirrorScript($git);

    $git->run($script, 60);
    $git->run($script, 60);

    $calls = sshServerCalls($this->processes);
    expect($calls)->toBe(expectedMirrorCalls('', [$script, $script]))
        ->and($script)->toContain('SUPERSECRETTOKEN')
        ->and($script)->toContain(base64_encode("PRIVATE-KEY-MATERIAL\n"));
    foreach ($this->processes as $process) {
        $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
        expect($command)->not->toContain('SUPERSECRETTOKEN')
            ->and($command)->not->toContain(base64_encode("PRIVATE-KEY-MATERIAL\n"));
    }
});

it('prefixes sudo for a non-root server', function () {
    $this->server->update(['user' => 'deploy']);
    $this->server->refresh();
    fakeMirrorProcesses($this->processes, fn () => Process::result(output: "@@END\n"));

    (new SshMirrorGit($this->server))->run('echo "@@END"', 60);

    expect(sshServerCalls($this->processes))->toBe(expectedMirrorCalls('sudo ', ['echo "@@END"']));
});

it('throws a runner exception when the container cannot run', function () {
    fakeMirrorProcesses($this->processes, fn (string $command) => str_contains($command, 'docker run')
        ? Process::result(errorOutput: 'Connection reset by peer', exitCode: 255)
        : Process::result());

    expect(fn () => (new SshMirrorGit($this->server))->run('echo', 60))->toThrow(AffectedRunnerException::class, 'Connection reset by peer');
    expect(collect(sshServerCalls($this->processes))->filter(fn (array $call) => str_contains($call['remote'], 'docker run')))->toHaveCount(1);
});

it('binds the git evaluator', function () {
    expect(app(AffectedRunner::class))->toBeInstanceOf(GitEvaluator::class);
});
