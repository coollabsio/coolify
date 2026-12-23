<?php

namespace App\Actions\Application;

use App\Enums\ApplicationDeploymentStatus;
use App\Jobs\ApplicationDeploymentJob;
use App\Models\Application;
use App\Models\ApplicationDeploymentQueue;
use App\Models\EnvironmentVariable;
use App\Services\ImageScan\SecurityCard;
use App\Services\Security\SensitiveDataRedactor;
use Illuminate\Support\Collection;

/**
 * The log lines of a deployment as the deployment page shows, copies, and downloads them, with secrets hidden
 * (Livewire Project\Application\Deployment\Show and its Svelte page App\Http\Controllers\Web\Resource\DeploymentController).
 * The caller authorizes: `view` on the application for the shown and exported lines, `update` for allLogs().
 */
final class ReadDeploymentLogs
{
    /**
     * @var array{known: list<string>, locked: list<string>}|null
     */
    private ?array $displayRedactionSecrets = null;

    public function __construct(
        private readonly Application $application,
        private readonly ApplicationDeploymentQueue $deployment,
        private readonly bool $deploymentDone,
    ) {}

    /**
     * The displayed log lines, with secrets hidden. Lines stored before write-time redaction can still hold values.
     * Remote secrets are fetched only for deployments that are done, so a poll does not call the secret manager. A running
     * deployment writes redacted lines already. A done one can hold an older value that was moved to a secret manager later.
     * A private key spans many lines, so its block becomes one redacted line, as in the export.
     *
     * @return Collection<int, array{line: string, timestamp: string, stderr: bool, hidden: bool, command?: bool}>
     */
    public function lines(): Collection
    {
        $secrets = $this->displayRedactionSecrets ??= $this->redactionSecrets(resolveRemoteSecrets: $this->deploymentDone);
        $redactor = app(SensitiveDataRedactor::class);
        $insidePrivateKey = false;

        return decode_remote_command_output($this->deployment)
            ->map(function (array $line) use ($redactor, $secrets, &$insidePrivateKey): ?array {
                $text = (string) $line['line'];
                if ($insidePrivateKey) {
                    if (preg_match('/-----END [A-Z ]*PRIVATE KEY-----/', $text, $end, PREG_OFFSET_CAPTURE) !== 1) {
                        return null;
                    }
                    $insidePrivateKey = false;
                    $text = substr($text, $end[0][1] + strlen($end[0][0]));
                    if (trim($text) === '') {
                        return null;
                    }
                }
                if (preg_match('/-----BEGIN [A-Z ]*PRIVATE KEY-----(?!.*-----END [A-Z ]*PRIVATE KEY-----)/', $text, $begin, PREG_OFFSET_CAPTURE) === 1) {
                    $insidePrivateKey = true;
                    $text = substr($text, 0, $begin[0][1]).REDACTED;
                }
                $line['line'] = $redactor->redactText($text, $secrets['known'], $secrets['locked']);

                return $line;
            })
            ->filter()
            ->values();
    }

    /**
     * The displayed log lines that match the search, with secrets hidden.
     */
    public function export(bool $withTimestamps = true, string $search = ''): string
    {
        $search = mb_strtolower(trim($search));
        $lines = $this->lines()
            ->map(fn (array $line): array => [
                'timestamp' => $line['timestamp'],
                'text' => self::lineText($line),
            ])
            ->filter(fn (array $line): bool => $search === '' || str_contains(mb_strtolower($line['timestamp'].' '.$line['text']), $search))
            ->map(fn (array $line): string => $withTimestamps ? $line['timestamp'].' '.$line['text'] : $line['text'])
            ->join("\n");

        return sanitizeLogsForExport($lines, $this->redactionSecrets());
    }

    /**
     * Every log line, also the debug lines, with secrets hidden.
     */
    public function allLogs(): string
    {
        $logs = decode_remote_command_output($this->deployment, includeAll: true)
            ->map(fn (array $line): string => $line['timestamp'].' '.($line['hidden'] ? '[DEBUG] ' : '').self::lineText($line))
            ->join("\n");

        return sanitizeLogsForExport($logs, $this->redactionSecrets());
    }

    /**
     * Gate result of the deployment, for the log toolbar. Null when the gate passed or did not run. `action` is the
     * sentence of the action that fixes the blocked image, from the Security page.
     *
     * @return array{result: array<string, mixed>, blocked: bool, action: ?string}|null
     */
    public static function imageScanGate(Application $application, ApplicationDeploymentQueue $deployment): ?array
    {
        if (! $deployment->isImageScanBlocked() && ! $deployment->isImageScanSkipped()) {
            return null;
        }

        return [
            'result' => $deployment->scan_gate_result,
            'blocked' => $deployment->isImageScanBlocked(),
            'action' => $deployment->isImageScanBlocked() ? SecurityCard::gateAction($application, $deployment)['sentence'] ?? null : null,
        ];
    }

    /**
     * A git command of Coolify failed because the Git host sent another SSH host key. Only failed deployments are
     * checked, so the logs are not searched on each poll of a running deployment.
     */
    public static function gitHostKeyChanged(ApplicationDeploymentQueue $deployment): bool
    {
        return $deployment->status === ApplicationDeploymentStatus::FAILED->value
            && str_contains((string) $deployment->logs, ApplicationDeploymentJob::GIT_HOST_KEY_CHANGED_HINT);
    }

    /**
     * The text of a line as the page shows it: a command starts with "[CMD]: ".
     *
     * @param  array{line: string, command?: bool|null}  $line
     */
    public static function lineText(array $line): string
    {
        return (! empty($line['command']) ? '[CMD]: ' : '').trim($line['line']);
    }

    /**
     * @return array{known: list<string>, locked: list<string>}
     */
    private function redactionSecrets(bool $resolveRemoteSecrets = true): array
    {
        $secrets = EnvironmentVariable::logRedactionSecretsFor(
            $this->application,
            includePreview: (int) $this->deployment->pull_request_id !== 0,
            resolveRemoteSecrets: $resolveRemoteSecrets,
        );
        if (auth()->user()?->cannot('update', $this->application)) {
            $secrets['known'] = array_values(array_merge($secrets['known'], $this->commandAndConfigurationValues()));
        }

        return $secrets;
    }

    /**
     * The commands and configuration of the application (Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES), as the
     * deployment writes them into commands and error messages: as stored, on one line, and escaped for `sh -c '...'`.
     * Only users who can change the application may read them.
     *
     * @return list<string>
     */
    private function commandAndConfigurationValues(): array
    {
        return collect(Application::COMMAND_AND_CONFIGURATION_ATTRIBUTES)
            ->map(fn (string $attribute) => trim((string) $this->application->getAttribute($attribute)))
            ->filter()
            ->flatMap(function (string $value): array {
                $oneLine = str_replace(["\r\n", "\r", "\n"], ' ', $value);

                return [$value, $oneLine, str_replace("'", "'\\''", $oneLine)];
            })
            ->unique()
            ->values()
            ->all();
    }
}
