<?php

use Illuminate\Process\PendingProcess;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Str;

/**
 * The text of a faked process: its command line and its stdin. SSH command batches go to the
 * server on stdin, so assertions on remote commands must read both.
 */
function remoteProcessScript(PendingProcess $process): string
{
    $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;

    return is_string($process->input) && $process->input !== '' ? $command."\n".$process->input : $command;
}

/**
 * Process::fake() with command patterns that also match the SSH command batch on stdin.
 * Unmatched processes get an empty successful result.
 *
 * @param  array<string, mixed>  $handlers  pattern => result or closure, as for Process::fake()
 */
function fakeRemoteProcesses(array $handlers): void
{
    Process::fake(function (PendingProcess $process) use ($handlers) {
        $script = remoteProcessScript($process);
        foreach ($handlers as $pattern => $handler) {
            if (is_numeric($pattern) || $pattern === '*' || Str::is($pattern, $script)) {
                return $handler instanceof Closure ? $handler($process) : $handler;
            }
        }

        return Process::result();
    });
}

/**
 * Server commands as one script that runs on this machine. The commands write Git SSH files to
 * /root/.ssh, because they run as root on the server (directly or through sudo). The test can run
 * as a non-root user, so these files go to $sshDirectory.
 *
 * @param  iterable<string>  $commands
 */
function localServerScript(iterable $commands, string $sshDirectory): string
{
    return str_replace('/root/.ssh', $sshDirectory, collect($commands)->implode("\n"))."\n";
}

/**
 * The output of LocalFileVolume::remoteFileStateCommand() when every checked path has the same state.
 */
function remoteFileStatesOutput(string $state, int $paths = 20): string
{
    return implode("\n", array_map(fn (int $index) => "{$index}:{$state}", range(1, $paths)));
}

/**
 * The commands that reach the server, in order, without the SSH transport around them: the
 * local `timeout` limit, the remote command line, and its stdin. Connection checks of the
 * SSH multiplexer (`-O check`, `true`, the health check) are left out.
 *
 * @param  iterable<PendingProcess>  $processes
 * @return list<array{timeout: ?int, remote: string, stdin: string}>
 */
function sshServerCalls(iterable $processes): array
{
    $calls = [];
    foreach ($processes as $process) {
        $command = is_array($process->command) ? implode(' ', $process->command) : (string) $process->command;
        if (! preg_match("/^(?:timeout (\\d+) )?ssh .* -- '[^']+'@'[^']+' (.+)$/s", $command, $match)) {
            continue;
        }
        if (in_array($match[2], ['true', "'echo \"health_check_ok\"'"], true)) {
            continue;
        }
        $calls[] = [
            'timeout' => $match[1] === '' ? null : (int) $match[1],
            'remote' => $match[2],
            'stdin' => is_string($process->input) ? $process->input : '',
        ];
    }

    return $calls;
}
