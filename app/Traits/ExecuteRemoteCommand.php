<?php

namespace App\Traits;

use App\Actions\CoolifyTask\RunRemoteProcess;
use App\Enums\ApplicationDeploymentStatus;
use App\Exceptions\DeploymentException;
use App\Helpers\SshMultiplexingHelper;
use App\Models\EnvironmentVariable;
use App\Models\Server;
use App\Services\Security\SensitiveDataRedactor;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Process;
use Illuminate\Support\Str;
use Illuminate\Support\Stringable;

trait ExecuteRemoteCommand
{
    use SshRetryable;

    private const SENSITIVE_COMMAND_PLACEHOLDER = '[command hidden because it contains sensitive data]';

    public ?string $save = null;

    public static int $batch_counter = 0;

    /** @var array{known: array<int, string>, locked: array<int, string>}|null */
    private ?array $logRedactionSecrets = null;

    /** @var array<int, string>|null */
    private ?array $remoteSecretLogRedactionValues = null;

    private function redact_sensitive_info(string $text): string
    {
        try {
            // Remote secrets come from the job's remote_secrets_cache below, so they are not fetched again.
            $this->logRedactionSecrets ??= EnvironmentVariable::logRedactionSecretsFor(
                $this->application ?? null,
                isset($this->pull_request_id) && $this->pull_request_id !== 0,
                resolveRemoteSecrets: false,
            );
        } catch (\Throwable) {
            return REDACTED;
        }

        $remoteSecrets = isset($this->remote_secrets_cache)
            ? ($this->remoteSecretLogRedactionValues ??= EnvironmentVariable::remoteSecretLogRedactionValues($this->remote_secrets_cache))
            : [];

        return app(SensitiveDataRedactor::class)->redactText(
            $text,
            $this->logRedactionSecrets['known'],
            array_merge($this->logRedactionSecrets['locked'], $remoteSecrets),
        );
    }

    /**
     * Remote secrets are never stored in Coolify, so the deployment log model must get them from the job.
     */
    private function registerRemoteSecretsForLogs(): void
    {
        if (isset($this->application_deployment_queue, $this->remote_secrets_cache)) {
            $this->application_deployment_queue->redactRemoteSecrets($this->remote_secrets_cache);
        }
    }

    public function execute_remote_command(...$commands)
    {
        static::$batch_counter++;
        if ($commands instanceof Collection) {
            $commandsText = $commands;
        } else {
            $commandsText = collect($commands);
        }
        if ($this->server instanceof Server === false) {
            throw new \RuntimeException('Server is not set or is not an instance of Server model');
        }
        $this->registerRemoteSecretsForLogs();
        $commandsText->each(function ($single_command) {
            $command = data_get($single_command, 'command') ?? $single_command[0] ?? null;
            if ($command === null) {
                throw new \RuntimeException('Command is not set');
            }
            $hidden = data_get($single_command, 'hidden', false);
            $customType = data_get($single_command, 'type');
            $ignore_errors = data_get($single_command, 'ignore_errors', false);
            $append = data_get($single_command, 'append', true);
            $command_hidden = data_get($single_command, 'command_hidden', false);
            $skip_command_log = data_get($single_command, 'skip_command_log', false);
            $sensitive = (bool) data_get($single_command, 'sensitive', false);
            $input = data_get($single_command, 'input');
            $skip_cancellation_check = data_get($single_command, 'skip_cancellation_check', false);
            $this->save = data_get($single_command, 'save');
            if ($this->server->isNonRoot()) {
                if (str($command)->startsWith('docker exec')) {
                    $command = str($command)->replace('docker exec', 'sudo docker exec');
                } else {
                    $command = parseLineForSudo($command, $this->server);
                }
            }

            // Check for cancellation before executing commands. Cleanup commands must also run after a cancel.
            if (! $skip_cancellation_check && isset($this->application_deployment_queue)) {
                $this->application_deployment_queue->refresh();
                if ($this->application_deployment_queue->status === ApplicationDeploymentStatus::CANCELLED_BY_USER->value) {
                    throw new \RuntimeException('Deployment cancelled by user', 69420);
                }
            }

            $maxRetries = config('constants.ssh.max_retries');
            $attempt = 0;
            $lastError = null;
            $commandExecuted = false;

            while (! $commandExecuted) {
                try {
                    $this->executeCommandWithProcess($command, $hidden, $customType, $append, $ignore_errors, $command_hidden, $skip_command_log, $input, $sensitive);
                    $commandExecuted = true;
                } catch (\RuntimeException|DeploymentException $e) {
                    $lastError = $e;
                    $errorMessage = $e->getMessage();
                    $attemptLimit = $this->sshAttemptLimit($e, $maxRetries);
                    // Only retry if it's an SSH connection error and we haven't exhausted retries
                    if ($this->isRetryableSshFailure($e) && $attempt < $attemptLimit - 1) {
                        $attempt++;
                        $delay = $this->calculateRetryDelay($attempt - 1);

                        // Add log entry for the retry
                        if (isset($this->application_deployment_queue)) {
                            $this->addRetryLogEntry($attempt, $attemptLimit, $delay, $e instanceof DeploymentException ? $e->summary() : $errorMessage, $e instanceof DeploymentException ? $e->sensitiveDetail() : null);

                            // Check for cancellation during retry wait
                            if (! $skip_cancellation_check) {
                                $this->application_deployment_queue->refresh();
                                if ($this->application_deployment_queue->status === ApplicationDeploymentStatus::CANCELLED_BY_USER->value) {
                                    throw new \RuntimeException('Deployment cancelled by user during retry', 69420);
                                }
                            }
                        }

                        sleep($delay);
                    } else {
                        // Not retryable or max retries reached
                        throw $e;
                    }
                }
            }

            // If we exhausted all retries and still failed
            if (! $commandExecuted && $lastError) {
                // Now we can set the status to FAILED since all retries have been exhausted
                // But only if the deployment hasn't already been marked as FINISHED
                if (isset($this->application_deployment_queue)) {
                    // Avoid clobbering a deployment that may have just been marked FINISHED
                    $this->application_deployment_queue->newQuery()
                        ->where('id', $this->application_deployment_queue->id)
                        ->where('status', '!=', ApplicationDeploymentStatus::FINISHED->value)
                        ->update([
                            'status' => ApplicationDeploymentStatus::FAILED->value,
                            'finished_at' => now(),
                        ]);
                }
                throw $lastError;
            }
        });
    }

    /**
     * Execute the actual command with process handling. Without $input, the command goes to the remote shell
     * over SSH stdin, so its secrets are not in a command line on the Coolify host. With $input, the command
     * is the SSH argument and the content goes to it over SSH stdin.
     */
    private function executeCommandWithProcess($command, $hidden, $customType, $append, $ignore_errors, $command_hidden = false, $skip_command_log = false, ?string $input = null, bool $sensitive = false)
    {
        if ($command_hidden && ! $skip_command_log && isset($this->application_deployment_queue)) {
            $this->application_deployment_queue->addLogEntry('[CMD]: '.$this->redact_sensitive_info($command), hidden: true);
        }

        if ($input === null) {
            $remote_command = SshMultiplexingHelper::generateSshBatchCommand($this->server);
            $input = SshMultiplexingHelper::sshBatchInput((string) $command);
        } else {
            $remote_command = SshMultiplexingHelper::generateSshStdinCommand($this->server, $command);
        }
        $addLogEntry = function (string $type, string $output) use ($command, $hidden, $customType, $command_hidden, $skip_command_log, $sensitive): void {
            // Sanitize output to ensure valid UTF-8 encoding before JSON encoding
            $log_output = str(sanitize_utf8_text($output))->trim();
            if ($log_output->startsWith('╔')) {
                $log_output = "\n".$log_output;
            }

            $this->application_deployment_queue->addLogEntry(
                message: $skip_command_log ? $this->redactSensitiveCommandPayloads((string) $log_output, (string) $command) : (string) $log_output,
                type: $customType ?? ($type === 'err' ? 'stderr' : 'stdout'),
                hidden: $hidden,
                command: $skip_command_log || $command_hidden ? null : $command,
                batch: static::$batch_counter,
                sensitive: $sensitive,
            );
        };
        // Output is logged per complete line, so a secret split across two output chunks is still redacted.
        $pending = [];
        $handleOutput = function (string $type, string $output) use ($addLogEntry, $append, &$pending): void {
            $pending[$type] = ($pending[$type] ?? '').$output;
            $complete_output = RunRemoteProcess::takeCompleteOutput($pending[$type]);
            if ($complete_output !== '') {
                $addLogEntry($type, $complete_output);
            }

            $this->saveCommandOutput(sanitize_utf8_text($output), $append);
        };
        // The changed host key warning of ssh is left out of logs and saved output; noticeHostKeyMismatch() reads the raw stderr.
        $heldStderr = '';
        $releaseHeldStderr = function () use ($handleOutput, &$heldStderr): void {
            $stderr = SshMultiplexingHelper::filterHostKeyChangedWarning($heldStderr, '', final: true);
            if ($stderr !== '') {
                $handleOutput('err', $stderr);
            }
        };
        $process = Process::timeout(config('constants.ssh.command_timeout'))->idleTimeout(3600)->input($input)->start($remote_command, function (string $type, string $output) use ($handleOutput, $releaseHeldStderr, &$heldStderr) {
            if ($type === 'err') {
                $output = SshMultiplexingHelper::filterHostKeyChangedWarning($heldStderr, $output);
                if ($output === '') {
                    return;
                }
            } else {
                $releaseHeldStderr();
            }

            $handleOutput($type, $output);
        });
        $this->application_deployment_queue->update([
            'current_process_id' => $process->id(),
        ]);

        try {
            $process_result = $process->wait();
        } finally {
            $releaseHeldStderr();
            foreach ($pending as $type => $output) {
                $remaining_output = RunRemoteProcess::takeCompleteOutput($pending[$type], final: true);
                if ($remaining_output !== '') {
                    $addLogEntry($type, $remaining_output);
                }
            }
        }
        SshMultiplexingHelper::noticeHostKeyMismatch($this->server, $process_result);
        if ($process_result->exitCode() !== 0) {
            if (! $ignore_errors) {
                // Check if deployment was cancelled while command was running
                if (isset($this->application_deployment_queue)) {
                    $this->application_deployment_queue->refresh();
                    if ($this->application_deployment_queue->status === ApplicationDeploymentStatus::CANCELLED_BY_USER->value) {
                        throw new \RuntimeException('Deployment cancelled by user', 69420);
                    }
                }

                // Don't immediately set to FAILED - let the retry logic handle it
                // This prevents premature status changes during retryable SSH errors
                $error = $process_result->errorOutput();
                if (empty($error)) {
                    // A silent exit 255 can be a refused SSH handshake or the remote command itself (a PHP fatal error in a
                    // pre-deployment command), so it must not look like a retryable SSH error: a retry would run the command again.
                    $error = $process_result->output() ?: 'Command failed with no error output';
                }
                $failureMessage = $this->commandFailureMessage((string) $command, (int) $process_result->exitCode(), (string) $error, $skip_command_log);
                if ($sensitive) {
                    // The error is output of the application (for example a pre-deployment command), which only users
                    // who can change the application may read, like the other output of this command.
                    $summary = Str::before($failureMessage, "\nError: ");
                    throw DeploymentException::withSensitiveDetail($summary, ltrim(Str::after($failureMessage, $summary), "\n"), (int) $process_result->exitCode());
                }
                throw new DeploymentException($failureMessage, (int) $process_result->exitCode());
            }
        }
    }

    /**
     * Commands marked with skip_command_log embed secrets (for example base64 encoded .env files or
     * private keys), so their text must never reach a log line or an exception message.
     */
    private function commandFailureMessage(string $command, int $exitCode, string $error, bool $isSensitiveCommand): string
    {
        if ($isSensitiveCommand) {
            $commandText = self::SENSITIVE_COMMAND_PLACEHOLDER;
            $error = $this->redactSensitiveCommandPayloads($error, $command);
        } else {
            $commandText = $this->redact_sensitive_info($command);
        }

        $error = $this->redact_sensitive_info($error);

        return "Command execution failed (exit code {$exitCode}): {$commandText}\nError: {$error}".$this->dockerNetworkGatewayHint($error).$this->registryLoginHint($error).$this->sshConnectionLostHint($exitCode);
    }

    /**
     * A registry that refuses a pull or push gives only a generic Docker error, which does not tell on which server
     * the login is missing. With a build server or a Coolify host that is not the deployment server, users often log
     * in on the wrong server, or as another user than the SSH user.
     */
    private function registryLoginHint(string $error): string
    {
        if (! preg_match('~pull access denied|requested access to the resource is denied|no basic auth credentials|unauthorized: authentication required|/v2/[^"\s]*": (?:unauthorized|denied)~i', $error)) {
            return '';
        }

        return "\nThe registry refused access to the image. Deployments use the Docker registry logins of the SSH user ({$this->server->user}) on the server {$this->server->name}. Log in to the registry on the Registries page of this server, then deploy again. If a 'docker pull' of the image on the server also fails, the token cannot read the image: check its scopes.";
    }

    /**
     * SSH exits with 255 when the connection closes, so the output of the remote command stops without an error.
     */
    private function sshConnectionLostHint(int $exitCode): string
    {
        if ($exitCode !== 255) {
            return '';
        }

        return "\nExit code 255 usually means that the SSH connection to the server closed before the command finished. Check the network between Coolify and the server, and the sshd logs and memory usage of the server, then deploy again.";
    }

    /**
     * Docker Engine 27.0 to 28.0.0 reports an IPv6 network gateway with its prefix length (fd00::1/64) until the
     * daemon restarts, and newer Docker CLI and Compose versions fail to parse it.
     *
     * @see https://github.com/moby/moby/pull/49520
     */
    private function dockerNetworkGatewayHint(string $error): string
    {
        if (! preg_match('~ParseAddr\("[0-9A-Fa-f:.]+/\d+"\)~', $error)) {
            return '';
        }

        return "\nDocker Engine on this server reports a Docker network gateway with a prefix length, which is a Docker Engine bug fixed in 28.0.1. Run 'systemctl restart docker' on the server (this restarts all containers) or upgrade Docker Engine, then deploy again.";
    }

    /**
     * Removes the encoded payloads of a sensitive command from output that could echo the command.
     */
    private function redactSensitiveCommandPayloads(string $text, string $command): string
    {
        if ($text === '' || preg_match_all('~[A-Za-z0-9+/]{16,}={0,2}~', $command, $matches) === false) {
            return $text;
        }

        $payloads = collect($matches[0])
            ->unique()
            ->filter(function (string $candidate): bool {
                $decoded = base64_decode($candidate, true);

                return $decoded !== false
                    && mb_check_encoding($decoded, 'UTF-8')
                    && preg_match('/[^\P{C}\t\n\r]/u', $decoded) !== 1;
            })
            ->sortByDesc(fn (string $payload): int => strlen($payload))
            ->values()
            ->all();

        return $payloads === [] ? $text : str_replace($payloads, REDACTED, $text);
    }

    private function saveCommandOutput(string $output, bool $append): void
    {
        if (! $this->save) {
            return;
        }

        if ($append) {
            $currentValue = $this->saved_outputs->get($this->save, '');
            $this->saved_outputs->put($this->save, str($currentValue.$output));

            return;
        }

        $this->saved_outputs->put($this->save, str($output)->trim());
    }

    private function trimmedSavedOutput(string $key): Stringable
    {
        return str($this->saved_outputs->get($key))->trim();
    }

    /**
     * Add a log entry for SSH retry attempts
     */
    private function addRetryLogEntry(int $attempt, int $maxRetries, int $delay, string $errorMessage, ?string $sensitiveDetail = null)
    {
        $retryMessage = "SSH connection failed. Retrying... (Attempt {$attempt}/{$maxRetries}, waiting {$delay}s)\nError: {$errorMessage}";

        $this->registerRemoteSecretsForLogs();
        $this->application_deployment_queue->addLogEntry(
            message: $retryMessage,
            batch: static::$batch_counter,
        );
        if ($sensitiveDetail !== null) {
            $this->application_deployment_queue->addLogEntry(
                message: $sensitiveDetail,
                batch: static::$batch_counter,
                sensitive: true,
            );
        }
    }
}
