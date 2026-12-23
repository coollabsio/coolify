<?php

namespace App\Livewire\Project\Shared;

use App\Actions\Docker\ReadContainerLogs;
use App\Actions\Docker\ReadMergedContainerLogs;
use App\Actions\Sentinel\FetchContainerLogs;
use App\Actions\Shared\SaveLogTimestamps;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\Node;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Models\StandaloneClickhouse;
use App\Models\StandaloneDragonfly;
use App\Models\StandaloneInfluxdb;
use App\Models\StandaloneKeydb;
use App\Models\StandaloneMariadb;
use App\Models\StandaloneMongodb;
use App\Models\StandaloneMysql;
use App\Models\StandalonePostgresql;
use App\Models\StandaloneRedis;
use App\Models\StandaloneSqlite;
use App\Services\ProjectConfig\ManagedResources;
use App\Support\ContainerLogArchive;
use App\Support\ValidationPatterns;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Renderless;
use Livewire\Component;

class GetLogs extends Component
{
    use AuthorizesRequests;

    public const MAX_LOG_LINES = ReadContainerLogs::MAX_LOG_LINES;

    public const MAX_DISPLAY_SIZE_BYTES = ReadContainerLogs::MAX_DISPLAY_SIZE_BYTES;

    public const MAX_DOWNLOAD_SIZE_BYTES = ReadContainerLogs::MAX_DOWNLOAD_SIZE_BYTES;

    /** Docker log timestamp accepted by `--since`, for example 2026-09-28T10:15:30.123456789Z. */
    private const DOCKER_TIMESTAMP_PATTERN = ReadContainerLogs::DOCKER_TIMESTAMP_PATTERN;

    public string $errors = '';

    #[Locked]
    public Application|Service|StandalonePostgresql|StandaloneRedis|StandaloneMongodb|StandaloneMysql|StandaloneMariadb|StandaloneKeydb|StandaloneDragonfly|StandaloneClickhouse|StandaloneInfluxdb|StandaloneSqlite|NodeWorkload|null $resource = null;

    #[Locked]
    public ServiceApplication|ServiceDatabase|null $servicesubtype = null;

    /** A cluster application reads its logs from a Node through Sentinel instead of SSH. */
    #[Locked]
    public Server|Node $server;

    #[Locked]
    public ?string $container = null;

    /** The replica of a cluster application on the Node (decision 0042). */
    #[Locked]
    public int $instance = 1;

    /**
     * Containers of one service. Empty keeps the single-container log command.
     *
     * @var list<array{server: string, container: string, label: string}>
     */
    #[Locked]
    public array $sources = [];

    /**
     * Sentinel archive file of a removed container. Set, it replaces `docker logs` for $container.
     */
    #[Locked]
    public ?string $archiveFile = null;

    public ?string $displayName = null;

    public ?string $pull_request = null;

    public ?bool $streamLogs = false;

    public ?bool $showTimeStamps = true;

    public ?int $numberOfLines = 100;

    public bool $expandByDefault = false;

    public bool $collapsible = true;

    /** Why logs cannot be shown, such as a Sentinel without the container logs capability. */
    #[Locked]
    public ?string $logsUnavailableMessage = null;

    public bool $fill = false;

    public function mount()
    {
        if ($this->resource instanceof NodeWorkload) {
            return;
        }
        if (! is_null($this->resource)) {
            if ($this->resource->getMorphClass() === Application::class) {
                $this->showTimeStamps = $this->resource->settings->is_include_timestamps;
            } else {
                if ($this->servicesubtype) {
                    $this->showTimeStamps = $this->servicesubtype->is_include_timestamps;
                } else {
                    $this->showTimeStamps = $this->resource->is_include_timestamps;
                }
            }
            if ($this->resource?->getMorphClass() === Application::class) {
                if (str($this->container)->contains('-pr-')) {
                    $this->pull_request = 'Pull Request: '.str($this->container)->afterLast('-pr-')->beforeLast('_')->value();
                }
            }
        }
    }

    public function instantSave()
    {
        if (! is_null($this->resource)) {
            if (auth()->user()->cannot('update', $this->resource)) {
                return;
            }

            SaveLogTimestamps::run($this->resource, $this->container, (bool) $this->showTimeStamps);
        }
    }

    public function toggleTimestamps()
    {
        $previousValue = $this->showTimeStamps;
        $this->showTimeStamps = ! $this->showTimeStamps;

        try {
            $this->instantSave();
        } catch (\Throwable $e) {
            // Revert the flag to its previous value on failure
            $this->showTimeStamps = $previousValue;

            return handleError($e, $this);
        }
    }

    public function toggleStreamLogs()
    {
        $this->streamLogs = ! $this->streamLogs;
    }

    public function showAllLogs(): string
    {
        $this->numberOfLines = -1;

        return $this->getLogs();
    }

    /**
     * Return timestamped log output for the browser-side log viewer.
     *
     * The output is returned instead of stored in a public property, so it is
     * not included in the component snapshot on every request. When `$since`
     * holds a Docker timestamp, only lines from that moment onward are returned.
     */
    #[Renderless]
    public function getLogs(mixed $since = null): string
    {
        if ($this->sources !== []) {
            return $this->mergedLogs(is_array($since) ? $since : null, self::MAX_DISPLAY_SIZE_BYTES, '5MB', export: false);
        }
        if ($this->server instanceof Node) {
            if (! $this->canReadLogs()) {
                return 'Unauthorized.';
            }

            return $this->getClusterLogs($this->clusterLogTail(), is_string($since) ? $since : null);
        }

        if (! $this->canReadSingleContainer()) {
            return $this->singleContainerDenial();
        }

        $since = is_string($since) ? $since : null;
        if (is_string($since) && preg_match(self::DOCKER_TIMESTAMP_PATTERN, $since)) {
            $options = $this->sinceOptions($since);
        } else {
            $options = "-n {$this->resolveLogTail()} -t";
        }

        return $this->runLogCommand($this->logCommand($options), self::MAX_DISPLAY_SIZE_BYTES, '5MB');
    }

    /**
     * @param  bool  $hideSecrets  False returns the same raw output as the live view.
     */
    public function copyLogs(bool $hideSecrets = true): string
    {
        if ($this->sources !== []) {
            return $this->exportText($this->mergedLogs(null, self::MAX_DISPLAY_SIZE_BYTES, '5MB', export: false, stripTimestamps: ! $this->showTimeStamps), $hideSecrets);
        }
        if ($this->server instanceof Node) {
            return $this->canReadLogs() ? sanitizeLogsForExport($this->exportClusterLogs($this->clusterLogTail(), self::MAX_DISPLAY_SIZE_BYTES), $this->logRedactionSecrets()) : '';
        }
        if (! $this->canReadSingleContainer()) {
            return '';
        }

        $options = "-n {$this->resolveLogTail()}".($this->showTimeStamps ? ' -t' : '');

        return $this->exportText($this->runLogCommand($this->logCommand($options), self::MAX_DISPLAY_SIZE_BYTES, '5MB', $this->showTimeStamps), $hideSecrets);
    }

    /**
     * @param  bool  $hideSecrets  False returns the same raw output as the live view.
     */
    public function downloadAllLogs(bool $hideSecrets = true): string
    {
        if ($this->sources !== []) {
            return $this->exportText($this->mergedLogs(null, self::MAX_DOWNLOAD_SIZE_BYTES, '50MB', export: true, all: true), $hideSecrets);
        }
        if ($this->server instanceof Node) {
            return $this->canReadLogs() ? sanitizeLogsForExport($this->exportClusterLogs(FetchContainerLogs::MAX_LINES, self::MAX_DOWNLOAD_SIZE_BYTES), $this->logRedactionSecrets()) : '';
        }
        if (! $this->canReadSingleContainer()) {
            return '';
        }

        $command = $this->logCommand($this->showTimeStamps ? '-t' : '');

        return $this->exportText($this->runLogCommand($command, self::MAX_DOWNLOAD_SIZE_BYTES, '50MB', $this->showTimeStamps), $hideSecrets);
    }

    /**
     * Exported logs are often shared, so only team admins and owners can turn off redaction.
     * Other users always get the redacted copy.
     */
    private function exportText(string $logs, bool $hideSecrets): string
    {
        if (! $hideSecrets && $this->canExportRawLogs()) {
            return $logs;
        }

        return sanitizeLogsForExport($logs, $this->logRedactionSecrets());
    }

    private function canExportRawLogs(): bool
    {
        return ReadContainerLogs::canExportRaw(auth()->user(), $this->resource ?? $this->servicesubtype?->service ?? $this->server);
    }

    /**
     * One container keeps the previous denial text. An invalid name is distinct from a missing permission.
     */
    private function singleContainerDenial(): string
    {
        if (! $this->canReadLogs() || ! Server::ownedByCurrentTeam()->where('id', $this->server->id)->exists()) {
            return 'Unauthorized.';
        }
        if (! $this->server->isFunctional() || ! $this->container) {
            return '';
        }
        if (! ValidationPatterns::isValidContainerName($this->container)) {
            return 'Invalid container name.';
        }

        return '';
    }

    private function canReadSingleContainer(): bool
    {
        if (! $this->canReadLogs()) {
            return false;
        }
        if (! Server::ownedByCurrentTeam()->where('id', $this->server->id)->exists()) {
            return false;
        }
        if (! $this->server->isFunctional() || ! $this->container) {
            return false;
        }

        return ValidationPatterns::isValidContainerName($this->container);
    }

    /**
     * Environment values and database credentials of the resource whose logs are exported.
     *
     * @return array{known: array<int, string>, locked: array<int, string>}
     */
    private function logRedactionSecrets(): array
    {
        $resource = $this->resource ?? $this->servicesubtype?->service;

        return EnvironmentVariable::logRedactionSecretsFor($resource, includePreview: $resource instanceof Application && filled($this->pull_request));
    }

    /**
     * Read every container of one service and return one timestamp-ordered stream.
     * A source that is not one of this resource's servers, or whose container name
     * is not safe to pass to the shell, rejects the whole read before any command runs.
     *
     * @param  array<string, mixed>|null  $since
     */
    private function mergedLogs(?array $since, int $maxBytes, string $limitLabel, bool $export, bool $all = false, ?bool $stripTimestamps = null): string
    {
        $sources = $this->canReadLogs() && $this->resource !== null
            ? ReadMergedContainerLogs::authorizedSources($this->resource, $this->sources)
            : null;
        if ($sources === null) {
            return $export ? '' : 'Unauthorized.';
        }

        return ReadMergedContainerLogs::run(
            $sources,
            $since,
            $sources === [] ? 1000 : $this->resolveLogTail(),
            $maxBytes,
            $limitLabel,
            $export,
            $all,
            $stripTimestamps ?? ($export && ! $this->showTimeStamps),
        );
    }

    private function sinceOptions(string $since): string
    {
        return ReadContainerLogs::sinceOptions($since);
    }

    private function resolveLogTail(): int|string
    {
        if ($this->numberOfLines === -1) {
            return 'all';
        }
        if (is_null($this->numberOfLines) || $this->numberOfLines <= 0) {
            $this->numberOfLines = 1000;
        }
        if ($this->numberOfLines > self::MAX_LOG_LINES) {
            $this->numberOfLines = self::MAX_LOG_LINES;
        }

        return $this->numberOfLines;
    }

    private function logCommand(string $options, ?Server $server = null, ?string $container = null): string
    {
        $server ??= $this->server;
        if ($this->archiveFile === null) {
            return ReadContainerLogs::command($server, $container ?? (string) $this->container, $options);
        }

        return ContainerLogArchive::serverReadCommand($server, (string) $this->resource?->uuid, $this->archiveFile, $options);
    }

    private function runLogCommand(string $command, int $maxBytes, string $limitLabel, bool $timestamped = true): string
    {
        return ReadContainerLogs::run($this->server, $command, $maxBytes, $limitLabel, $timestamped);
    }

    /**
     * Cluster application logs come from Sentinel (`container.logs.v1`), which always sends timestamps.
     * A Docker timestamp in `$since` becomes Sentinel's whole-second `since_unix_seconds`; the browser
     * drops lines it already has.
     */
    private function getClusterLogs(int $lines, ?string $since = null): string
    {
        $sinceUnixSeconds = is_string($since) && preg_match(self::DOCKER_TIMESTAMP_PATTERN, $since)
            ? strtotime(substr($since, 0, 19).'Z')
            : null;

        try {
            $result = FetchContainerLogs::run($this->server, $this->resource, $lines, $sinceUnixSeconds ?: null, $this->instance);
        } catch (\RuntimeException $exception) {
            $this->logsUnavailableMessage = $exception->getMessage();

            return '';
        }

        $this->logsUnavailableMessage = null;

        return $this->formatClusterLogs($result['logs'], $result['truncated'], self::MAX_DISPLAY_SIZE_BYTES, timestamped: true);
    }

    private function exportClusterLogs(int $lines, int $maxBytes): string
    {
        try {
            $result = FetchContainerLogs::run($this->server, $this->resource, $lines, instance: $this->instance);
        } catch (\RuntimeException $exception) {
            $this->dispatch('error', $exception->getMessage());

            return '';
        }

        return $this->formatClusterLogs($result['logs'], $result['truncated'], $maxBytes, (bool) $this->showTimeStamps);
    }

    private function clusterLogTail(): int
    {
        if ($this->numberOfLines === -1 || $this->numberOfLines > FetchContainerLogs::MAX_LINES) {
            $this->numberOfLines = FetchContainerLogs::MAX_LINES;
        }
        if (is_null($this->numberOfLines) || $this->numberOfLines <= 0) {
            $this->numberOfLines = 1000;
        }

        return $this->numberOfLines;
    }

    private function canReadClusterLogs(): bool
    {
        $team = currentTeam();

        return $team !== null
            && $this->server instanceof Node
            && $this->resource instanceof NodeWorkload
            && $this->server->team_id === $team->id
            && $this->resource->team_id === $team->id
            && auth()->user()?->can('update', $this->resource) === true
            && $this->resource->nodes()->whereKey($this->server->id)->exists();
    }

    private function formatClusterLogs(string $logs, bool $truncated, int $maxBytes, bool $timestamped): string
    {
        $outputTruncated = strlen($logs) > $maxBytes;
        $logs = removeAnsiColors($outputTruncated ? substr($logs, 0, $maxBytes) : $logs);
        if (! $timestamped) {
            $logs = (string) preg_replace('/^\d{4}-\d{2}-\d{2}T\S+ /m', '', $logs);
        }
        $logs = rtrim($logs, "\n");
        if ($truncated) {
            $logs .= "\n\n[... Output truncated by Sentinel ...]";
        }
        if ($outputTruncated) {
            $logs .= "\n\n[... Output truncated at ".($maxBytes / 1024 / 1024).'MB limit ...]';
        }

        return $logs;
    }

    private function boundedLogCommand(string $command, int $maxBytes): string
    {
        return ReadContainerLogs::bounded($command, $maxBytes);
    }

    /**
     * Container output can contain secrets, so only users who can edit the resource (or the server,
     * for server-level containers) may read it. The coolify.json read-only lock does not hide logs.
     */
    private function canReadLogs(): bool
    {
        if ($this->server instanceof Node) {
            return $this->canReadClusterLogs();
        }
        if ($this->resource !== null) {
            return ManagedResources::canUpdateIgnoringFile(auth()->user(), $this->resource);
        }

        return auth()->user()?->can('update', $this->server) ?? false;
    }

    public function render()
    {
        return view('livewire.project.shared.get-logs', [
            'canReadLogs' => $this->canReadLogs(),
            'canExportRawLogs' => $this->canExportRawLogs(),
        ]);
    }
}
