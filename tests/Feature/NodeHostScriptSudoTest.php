<?php

use App\Actions\Node\InspectNodeHost;
use App\Actions\Node\PrepareNodeHost;
use App\Actions\Node\ValidateNode;
use App\Actions\Node\ValidateNodeCallback;
use App\Models\InstanceSettings;
use App\Models\Node;
use App\Models\PrivateKey;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Facades\Storage;
use Symfony\Component\Process\Process as ShellProcess;

uses(RefreshDatabase::class);

beforeEach(function () {
    InstanceSettings::forceCreate(['id' => 0]);
    Storage::fake('ssh-keys');
    $privateKey = PrivateKey::factory()->create();
    Storage::disk('ssh-keys')->put("ssh_key@{$privateKey->uuid}", $privateKey->private_key);
    $this->privateKey = $privateKey;

    $this->sandbox = sys_get_temp_dir().'/coolify-node-sudo-'.bin2hex(random_bytes(6));
    $this->bin = "{$this->sandbox}/bin";
    $this->log = "{$this->sandbox}/commands.log";
    File::ensureDirectoryExists($this->bin);
    File::put($this->log, '');

    foreach (['bash', 'base64', 'hostname', 'uname', 'getconf', 'awk', 'cut', 'cat'] as $tool) {
        symlink(trim((string) shell_exec('command -v '.escapeshellarg($tool))), "{$this->bin}/{$tool}");
    }
    $sudo = "#!/bin/bash\nprintf 'sudo %s\\n' \"\$1\" >> ".escapeshellarg($this->log)."\nexport ELEVATED=1\nexec \"\$@\"\n";
    File::put("{$this->bin}/sudo", $sudo);
    chmod("{$this->bin}/sudo", 0755);
    foreach (['apt-get', 'systemctl', 'ln', 'podman', 'curl'] as $tool) {
        $stub = "#!/bin/bash\nprintf '%s elevated=%s\\n' ".escapeshellarg($tool).' "${ELEVATED:-0}" >> '.escapeshellarg($this->log)."\n";
        if ($tool === 'podman') {
            $stub .= "[ \"\$1\" = info ] && echo '{}'\n";
        }
        File::put("{$this->bin}/{$tool}", $stub."exit 0\n");
        chmod("{$this->bin}/{$tool}", 0755);
    }

    $this->sentScripts = [];
    $this->startedAt = time();
    Process::fake(function (PendingProcess $process) {
        // The SSH command batch goes to the server on stdin.
        if (! is_string($process->input) || $process->input === '') {
            return Process::result();
        }
        $body = rtrim($process->input, PHP_EOL);
        $this->sentScripts[] = $body;

        $shell = new ShellProcess(['bash', '-se'], $this->sandbox, ['PATH' => $this->bin, 'ELEVATED' => false], $body, 30);
        $shell->run();

        return Process::result(output: $shell->getOutput(), errorOutput: $shell->getErrorOutput(), exitCode: $shell->getExitCode());
    });
});

afterEach(function () {
    File::deleteDirectory($this->sandbox);
});

function nodeWithSshUser(string $user, PrivateKey $privateKey): Node
{
    return Node::factory()->create([
        'team_id' => $privateKey->team_id,
        'private_key_id' => $privateKey->id,
        'user' => $user,
    ]);
}

/** @return list<string> */
function loggedHostCommands(string $log): array
{
    return array_values(array_filter(explode("\n", (string) file_get_contents($log))));
}

it('inspects the host inside one elevated shell for a non-root ssh user', function () {
    $facts = InspectNodeHost::run(nodeWithSshUser('coolify', $this->privateKey));

    expect($facts['package_manager'])->toBe('apt-get')
        ->and($facts['podman_installed'])->toBeFalse()
        ->and($facts['os'])->not->toBeEmpty()
        ->and(loggedHostCommands($this->log))->toContain('sudo bash')
        ->and(loggedHostCommands($this->log))->not->toContain('apt-get elevated=0');
});

/**
 * Lets the whole host script run without a write to the host of the test: the `sudo` of the sandbox moves
 * every /etc, /var, and /run path of the script below the sandbox, and the tools that install Podman are stubs.
 */
function relocateHostRootToSandbox(string $sandbox, string $bin, string $log): string
{
    $root = "{$sandbox}/root";
    File::ensureDirectoryExists("{$root}/etc/tmpfiles.d");
    File::ensureDirectoryExists("{$root}/var/run");
    File::put("{$root}/etc/os-release", "ID=ubuntu\nVERSION_ID=\"24.04\"\n");
    foreach (['mktemp', 'rm', 'install', 'sed', 'tr', 'sort', 'head'] as $tool) {
        symlink(trim((string) shell_exec('command -v '.escapeshellarg($tool))), "{$bin}/{$tool}");
    }
    foreach (['sha256sum', 'tar', 'cp', 'systemd-tmpfiles', 'ip'] as $tool) {
        File::put("{$bin}/{$tool}", "#!/bin/bash\nprintf '%s elevated=%s\\n' ".escapeshellarg($tool).' "${ELEVATED:-0}" >> '.escapeshellarg($log)."\nexit 0\n");
        chmod("{$bin}/{$tool}", 0755);
    }
    // The cgroup check reads the file system type of /sys/fs/cgroup.
    File::put("{$bin}/stat", "#!/bin/bash\necho cgroup2fs\n");
    chmod("{$bin}/stat", 0755);
    // A non-root user gets `sudo bash -c '... | base64 -d | bash'`, so the decoded script is relocated where it is decoded.
    // A script that still names a host path is replaced, so it can never run.
    [$base64, $sed, $grep] = array_map(fn (string $tool): string => trim((string) shell_exec('command -v '.escapeshellarg($tool))), ['base64', 'sed', 'grep']);
    $relocate = escapeshellarg('s#\(^\|[ "(>]\)/\(etc\|var\|run\)/#\1'.$root.'/\2/#g');
    $strip = escapeshellarg('s#'.$root.'/##g');
    $hostPath = escapeshellarg('\(^\|[^A-Za-z0-9_}/.-]\)/\(etc\|var\|run\)/');
    unlink("{$bin}/base64");
    File::put("{$bin}/base64", <<<SH
#!/bin/bash
script="\$({$base64} "\$@" | {$sed} {$relocate})"
if printf '%s\\n' "\$script" | {$sed} {$strip} | {$grep} -q {$hostPath}; then
    script='echo "The script still names a host path." >&2; exit 97'
fi
printf '%s\\n' "\$script"

SH);
    chmod("{$bin}/base64", 0755);

    return $root;
}

/** @return resource The listening Podman socket, linked from /var/run/docker.sock as on a prepared Node. */
function podmanSocketLinkedAsDockerSocket(string $root): mixed
{
    File::ensureDirectoryExists("{$root}/run/podman");
    $socket = stream_socket_server("unix://{$root}/run/podman/podman.sock");
    symlink("{$root}/run/podman/podman.sock", "{$root}/var/run/docker.sock");

    return $socket;
}

it('prepares the host with every package, Podman, service, and socket step elevated for a non-root ssh user', function () {
    $root = relocateHostRootToSandbox($this->sandbox, $this->bin, $this->log);
    // The script ends with `test -S /var/run/docker.sock`: on a Node it is a link to the Podman socket, not a Docker Engine socket.
    $socket = podmanSocketLinkedAsDockerSocket($root);

    try {
        PrepareNodeHost::run(nodeWithSshUser('coolify', $this->privateKey));
    } finally {
        fclose($socket);
    }

    $commands = loggedHostCommands($this->log);
    expect($commands)->toBe([
        'sudo bash',
        'apt-get elevated=1',
        'apt-get elevated=1',
        'ip elevated=1',
        'ip elevated=1',
        'curl elevated=1',
        'sha256sum elevated=1',
        'tar elevated=1',
        'systemctl elevated=1',
        'cp elevated=1',
        'systemctl elevated=1',
        'systemctl elevated=1',
        'systemctl elevated=1',
        'systemd-tmpfiles elevated=1',
        // The journald size limit (decision 0027) restarts systemd-journald.
        'systemctl elevated=1',
        'podman elevated=1',
    ])
        ->and(trim((string) file_get_contents("{$root}/etc/coolify/podman-version")))->toBe(PrepareNodeHost::PODMAN_VERSION)
        ->and(fileperms("{$root}/etc/coolify") & 0777)->toBe(0700)
        ->and(file_get_contents("{$root}/etc/tmpfiles.d/coolify-docker-socket.conf"))->toStartWith('L+ ')
        ->and(file_exists('/etc/coolify/podman-version') && filemtime('/etc/coolify/podman-version') >= $this->startedAt)->toBeFalse();
});

it('does not install Podman again when the host has the pinned version', function () {
    $root = relocateHostRootToSandbox($this->sandbox, $this->bin, $this->log);
    File::ensureDirectoryExists("{$root}/etc/coolify");
    File::put("{$root}/etc/coolify/podman-version", PrepareNodeHost::PODMAN_VERSION."\n");
    $socket = podmanSocketLinkedAsDockerSocket($root);

    try {
        PrepareNodeHost::run(nodeWithSshUser('coolify', $this->privateKey));
    } finally {
        fclose($socket);
    }

    expect(loggedHostCommands($this->log))->toBe([
        'sudo bash',
        'apt-get elevated=1',
        'apt-get elevated=1',
        'ip elevated=1',
        'ip elevated=1',
        'systemctl elevated=1',
        'systemctl elevated=1',
        'systemd-tmpfiles elevated=1',
        // The journald size limit (decision 0027) restarts systemd-journald.
        'systemctl elevated=1',
        'podman elevated=1',
    ]);
});

it('validates the callback url inside one elevated shell for a non-root ssh user', function () {
    ValidateNodeCallback::run(nodeWithSshUser('coolify', $this->privateKey), 'https://coolify.example.com');

    expect(loggedHostCommands($this->log))->toBe(['sudo bash', 'curl elevated=1']);
});

it('validates podman with root privileges for a non-root ssh user', function () {
    ValidateNode::run(nodeWithSshUser('coolify', $this->privateKey));

    $commands = loggedHostCommands($this->log);
    expect($commands[0] ?? null)->toBe('sudo bash')
        ->and($commands)->toContain('systemctl elevated=1')
        ->and(collect($commands)->filter(fn (string $line): bool => str_ends_with($line, 'elevated=0')))->toBeEmpty();
});

it('sends the raw scripts unchanged for a root ssh user', function () {
    $node = nodeWithSshUser('root', $this->privateKey);

    InspectNodeHost::run($node);
    ValidateNodeCallback::run($node, 'https://coolify.example.com');
    ValidateNode::run($node);
    try {
        PrepareNodeHost::run($node);
    } catch (Throwable) {
        // test -S /var/run/docker.sock depends on the host running the test.
    }

    expect($this->sentScripts[1])->toBe(ValidateNodeCallback::validationScript('https://coolify.example.com'))
        ->and($this->sentScripts[2])->toBe(ValidateNode::PODMAN_VALIDATION_COMMAND)
        ->and($this->sentScripts[3])->toBe(PrepareNodeHost::installationScript())
        ->and($this->sentScripts[0])->toContain('printf \'hostname=%s\n\' "$(hostname)"')
        ->and(loggedHostCommands($this->log))->not->toContain('sudo bash');
});
