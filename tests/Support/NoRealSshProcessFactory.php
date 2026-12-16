<?php

namespace Tests\Support;

use Closure;
use Illuminate\Process\Factory;
use Illuminate\Process\PendingProcess;
use RuntimeException;
use Symfony\Component\Process\ExecutableFinder;

/**
 * The process factory of every test. It refuses an SSH or SCP command that no Process::fake() handler matches,
 * so a test cannot connect to a real server or wait for an SSH timeout.
 */
class NoRealSshProcessFactory extends Factory
{
    /**
     * @param  Closure(string): void  $onRefused  gets each refused command line
     */
    public function __construct(public readonly Closure $onRefused) {}

    public function newPendingProcess()
    {
        $pendingProcess = new class($this) extends PendingProcess
        {
            public function run(array|string|null $command = null, ?callable $output = null)
            {
                $this->refuseRealSsh($command);

                return parent::run($command, $output);
            }

            public function start(array|string|null $command = null, ?callable $output = null)
            {
                $this->refuseRealSsh($command);

                return parent::start($command, $output);
            }

            private function refuseRealSsh(array|string|null $command): void
            {
                $commandLine = $this->toSymfonyProcess($command ?: $this->command)->getCommandline();

                if ($this->fakeFor($commandLine) === null && NoRealSshProcessFactory::reachesARealServer($commandLine)) {
                    ($this->factory->onRefused)($commandLine);

                    throw new RuntimeException('A test ran a real SSH command. Fake it with fakeRemoteProcesses(): '.$commandLine);
                }
            }
        };

        return $pendingProcess->withFakeHandlers($this->fakeHandlers);
    }

    public static function reachesARealServer(string $commandLine): bool
    {
        if (! preg_match("/^(?:'?timeout'? '?\d+'? )?'?(ssh|scp)'? /", $commandLine, $match)) {
            return false;
        }

        // A multiplexing control command (ssh -O check, ssh -O exit) talks only to a local socket.
        if (str_starts_with($commandLine, 'ssh -F /dev/null -O ')) {
            return false;
        }

        // A test can put a stub ssh or scp in a temporary directory on PATH, which runs the command on this machine.
        $program = (new ExecutableFinder)->find($match[1]);

        return $program === null || ! str_starts_with($program, sys_get_temp_dir().'/');
    }
}
