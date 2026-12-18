<?php

use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\PrivateKey;
use App\Models\Server;
use App\Models\Team;
use App\Services\RepositoryDetector;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Symfony\Component\Process\Process as LocalProcess;

uses(RefreshDatabase::class);

/**
 * Runs each SSH command batch of the scan on this machine. Before the cleanup batch removes the clone,
 * it records which file contents the clone downloaded.
 *
 * @return object{missingBlobs: ?string}
 */
function runScansOnThisMachine(string $sshDirectory): object
{
    $state = (object) ['missingBlobs' => null];
    Process::fake(function (PendingProcess $process) use ($sshDirectory, $state) {
        $script = (string) $process->input;
        if (preg_match('~^(?:sudo )?rm -rf (/tmp/[A-Za-z0-9-]+)$~m', $script, $cleanup) === 1) {
            $state->missingBlobs = (new LocalProcess(['git', '-C', "{$cleanup[1]}/checkout", 'rev-list', '--objects', '--missing=print', 'HEAD']))->mustRun()->getOutput();
        }
        $local = LocalProcess::fromShellCommandline(localServerScript([$script], $sshDirectory));
        $local->run();

        return Process::result($local->getOutput(), $local->getErrorOutput(), $local->getExitCode());
    });

    return $state;
}

test('repository scan downloads only the contents of the files it reads', function () {
    $repo = sys_get_temp_dir().'/scan-partial-'.bin2hex(random_bytes(8));
    $sshDirectory = "{$repo}-ssh";
    mkdir($repo);
    mkdir($repo.'/snapshots');
    file_put_contents($repo.'/Dockerfile', "FROM scratch\nEXPOSE 3100\n");
    file_put_contents($repo.'/.env.example', "PORT=3100\n");
    file_put_contents($repo.'/snapshots/0001.json', str_repeat('{"table":"users"}', 1000));
    $git = 'git -C '.escapeshellarg($repo);
    LocalProcess::fromShellCommandline("{$git} init -q -b main && {$git} config uploadpack.allowFilter true && {$git} add . && {$git} -c user.name=Test -c user.email=test@example.com commit -qm fixture")->mustRun();
    $snapshotBlob = trim(LocalProcess::fromShellCommandline("{$git} rev-parse HEAD:snapshots/0001.json")->mustRun()->getOutput());

    $application = (new Application)->forceFill(['git_repository' => "file://{$repo}", 'git_branch' => 'main', 'git_commit_sha' => 'HEAD']);
    $application->setRelation('settings', (new ApplicationSetting)->forceFill(['is_git_shallow_clone_enabled' => true, 'is_git_submodules_enabled' => false]));
    $application->setRelation('source', null);
    $application->setRelation('private_key', null);
    $team = Team::factory()->create();
    $server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);

    try {
        $state = runScansOnThisMachine($sshDirectory);
        $result = (new RepositoryDetector($application, '/', $server))->detect();

        expect($result->dockerfiles)->toBe(['Dockerfile'])
            ->and($result->dockerfilePorts)->toBe(['Dockerfile' => 3100])
            ->and($result->envFiles)->toBe(['.env.example' => "PORT=3100\n"])
            ->and($state->missingBlobs)->toContain("?{$snapshotBlob}");
    } finally {
        LocalProcess::fromShellCommandline('rm -rf -- '.escapeshellarg($repo).' '.escapeshellarg($sshDirectory))->mustRun();
    }
});
