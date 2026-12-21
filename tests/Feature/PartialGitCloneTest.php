<?php

use App\Models\Application;
use App\Models\ApplicationSetting;
use App\Models\Environment;
use App\Models\InstanceSettings;
use App\Models\PrivateKey;
use App\Models\Project;
use App\Models\Server;
use App\Models\StandaloneDocker;
use App\Models\Team;
use App\Services\RepositoryDetector;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Symfony\Component\Process\Process as LocalProcess;
use Symfony\Component\Yaml\Yaml;

uses(RefreshDatabase::class);

const PARTIAL_CLONE_SNAPSHOT = 'snapshots/0001.json';

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    config(['constants.ssh.mux_enabled' => false]);
    Server::flushIdentityMap();

    // A repository that allows clones without file contents, like GitHub, GitLab, and Gitea do.
    $this->root = sys_get_temp_dir().'/partial-clone-'.bin2hex(random_bytes(8));
    $this->repo = "{$this->root}/repo";
    mkdir("{$this->repo}/snapshots", 0755, true);
    mkdir("{$this->root}/bin");
    file_put_contents("{$this->root}/bin/sudo", "#!/bin/sh\nexec \"\$@\"\n");
    chmod("{$this->root}/bin/sudo", 0755);
    file_put_contents("{$this->repo}/Dockerfile", "FROM scratch\nEXPOSE 3100\n");
    file_put_contents("{$this->repo}/.env.example", "PORT=3100\n");
    file_put_contents("{$this->repo}/docker-compose.yml", "services:\n  web:\n    image: nginx\n");
    file_put_contents("{$this->repo}/".PARTIAL_CLONE_SNAPSHOT, str_repeat('{"table":"users"}', 1000));

    $team = Team::factory()->create();
    $this->server = Server::factory()->create(['team_id' => $team->id, 'private_key_id' => PrivateKey::factory()->create(['team_id' => $team->id])->id]);
    $this->team = $team;
});

afterEach(function () {
    (new LocalProcess(['rm', '-rf', '--', $this->root]))->run();
});

function commitPartialCloneRepository(string $repo): void
{
    $git = 'git -C '.escapeshellarg($repo);
    LocalProcess::fromShellCommandline("{$git} init -q -b main && {$git} config uploadpack.allowFilter true && {$git} add . && {$git} -c user.name=Test -c user.email=test@example.com commit -qm fixture")->mustRun();
}

function partialCloneBlob(string $repo, string $path): string
{
    return trim(LocalProcess::fromShellCommandline('git -C '.escapeshellarg($repo).' rev-parse '.escapeshellarg("HEAD:{$path}"))->mustRun()->getOutput());
}

/**
 * The file contents that the clone in $checkout does not have, one object ID per line.
 */
function partialCloneMissingBlobs(string $checkout): string
{
    $objects = (new LocalProcess(['git', '-C', $checkout, 'rev-list', '--objects', '--missing=print', 'HEAD']))->mustRun()->getOutput();

    return collect(explode("\n", $objects))->filter(fn (string $line) => str_starts_with($line, '?'))->map(fn (string $line) => substr($line, 1))->implode("\n");
}

/**
 * Runs each SSH command batch on this machine, with a `sudo` that only runs the command. Docker Compose and the
 * bind mount checks get fixed answers. $state records the missing file contents of the clone before the cleanup
 * removes it, and when the include resolution reads a file from it.
 *
 * @return object{beforeCleanup: ?string, atIncludeRead: ?string}
 */
function runServerCommandsOnThisMachine(string $root, string $flattenedCompose = ''): object
{
    $state = (object) ['beforeCleanup' => null, 'atIncludeRead' => null];
    Process::fake(function (PendingProcess $process) use ($root, $flattenedCompose, $state) {
        $script = (string) $process->input;
        if (str_contains($script, 'docker compose version --short')) {
            return Process::result('2.25.0');
        }
        if (str_contains($script, 'docker compose')) {
            return Process::result($flattenedCompose);
        }
        if (str_contains($script, 'for path in "$@"')) {
            return Process::result('1:missing');
        }
        if (str_contains($script, 'readlink -f')) {
            return Process::result('OK');
        }
        if (preg_match('~^(?:sudo )?rm -rf (/tmp/[A-Za-z0-9-]+)$~m', $script, $cleanup) === 1) {
            $state->beforeCleanup = partialCloneMissingBlobs("{$cleanup[1]}/checkout");
        }
        if (preg_match('~cd \'\\\\\'\'(/tmp/[A-Za-z0-9-]+/checkout)\'\\\\\'\'.* git show ~', $script, $includeRead) === 1) {
            $state->atIncludeRead = partialCloneMissingBlobs($includeRead[1]);
        }
        $local = LocalProcess::fromShellCommandline(localServerScript([$script], "{$root}/ssh"), env: ['PATH' => "{$root}/bin:".getenv('PATH')]);
        $local->run();

        return Process::result($local->getOutput(), $local->getErrorOutput(), $local->getExitCode());
    });

    return $state;
}

function partialCloneComposeApplication(object $test): Application
{
    $destination = StandaloneDocker::query()->where('server_id', $test->server->id)->firstOrFail();
    $environment = Environment::factory()->create(['project_id' => Project::factory()->create(['team_id' => $test->team->id])->id]);

    return Application::factory()->create([
        'environment_id' => $environment->id,
        'build_pack' => 'dockercompose',
        'git_repository' => "file://{$test->repo}",
        'git_branch' => 'main',
        'git_commit_sha' => 'HEAD',
        'base_directory' => '/',
        'docker_compose_location' => '/docker-compose.yml',
        'destination_id' => $destination->id,
        'destination_type' => $destination->getMorphClass(),
    ])->fresh();
}

test('repository scan downloads only the contents of the files it reads', function () {
    commitPartialCloneRepository($this->repo);
    $application = (new Application)->forceFill(['git_repository' => "file://{$this->repo}", 'git_branch' => 'main', 'git_commit_sha' => 'HEAD']);
    $application->setRelation('settings', (new ApplicationSetting)->forceFill(['is_git_shallow_clone_enabled' => true, 'is_git_submodules_enabled' => false]));
    $application->setRelation('source', null);
    $application->setRelation('private_key', null);

    $state = runServerCommandsOnThisMachine($this->root);
    $result = (new RepositoryDetector($application, '/', $this->server))->detect();

    expect($result->dockerfiles)->toBe(['Dockerfile'])
        ->and($result->dockerfilePorts)->toBe(['Dockerfile' => 3100])
        ->and($result->envFiles)->toBe(['.env.example' => "PORT=3100\n"])
        ->and($state->beforeCleanup)->toContain(partialCloneBlob($this->repo, PARTIAL_CLONE_SNAPSHOT));
});

test('loading a Compose file downloads only the contents of the Compose file', function () {
    commitPartialCloneRepository($this->repo);
    $application = partialCloneComposeApplication($this);

    $state = runServerCommandsOnThisMachine($this->root);
    $application->loadComposeFile();

    expect(Yaml::parse($application->refresh()->docker_compose_raw)['services'])->toHaveKey('web')
        ->and($state->beforeCleanup)->toContain(partialCloneBlob($this->repo, PARTIAL_CLONE_SNAPSHOT))
        ->and($state->beforeCleanup)->not->toContain(partialCloneBlob($this->repo, 'docker-compose.yml'));
});

test('a Compose file with an include reads the included file from a clone with all file contents', function () {
    file_put_contents("{$this->repo}/docker-compose.yml", "include:\n  - ./extra.yml\nservices:\n  web:\n    image: nginx\n");
    file_put_contents("{$this->repo}/extra.yml", "services:\n  extra:\n    image: redis\n");
    commitPartialCloneRepository($this->repo);
    $application = partialCloneComposeApplication($this);

    $state = runServerCommandsOnThisMachine($this->root, "services:\n  extra:\n    image: redis\n  web:\n    image: nginx\n");
    $application->loadComposeFile();

    expect(array_keys(Yaml::parse($application->refresh()->docker_compose_raw)['services']))->toBe(['extra', 'web'])
        ->and($state->atIncludeRead)->toBe('');
});

test('repository scan fails when Git cannot download a file that it reads', function (string $path) {
    commitPartialCloneRepository($this->repo);
    $blob = partialCloneBlob($this->repo, $path);
    unlink("{$this->repo}/.git/objects/".substr($blob, 0, 2).'/'.substr($blob, 2));
    $application = (new Application)->forceFill(['git_repository' => "file://{$this->repo}", 'git_branch' => 'main', 'git_commit_sha' => 'HEAD']);
    $application->setRelation('settings', (new ApplicationSetting)->forceFill(['is_git_shallow_clone_enabled' => true, 'is_git_submodules_enabled' => false]));
    $application->setRelation('source', null);
    $application->setRelation('private_key', null);

    runServerCommandsOnThisMachine($this->root);

    expect(fn () => (new RepositoryDetector($application, '/', $this->server))->detect())->toThrow(RuntimeException::class);
})->with(['Dockerfile' => 'Dockerfile', 'env template' => '.env.example']);
