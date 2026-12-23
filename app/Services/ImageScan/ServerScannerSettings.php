<?php

namespace App\Services\ImageScan;

use App\Actions\ImageScan\ScanImage;
use App\Actions\ImageScan\SetServerImageScanning;
use App\Jobs\PrepareImageScannerJob;
use App\Models\Server;
use App\Models\ServerSetting;
use Carbon\CarbonImmutable;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Str;
use Illuminate\Validation\Rule;

/**
 * The image scanning card of a server page: the scanner limits, the scanner state, and deleting the scanner data. The
 * logic of Livewire\ImageScan\ServerImageScanning and of its Svelte version (Web\Server\ServerImageScanningController).
 * Callers authorize first.
 */
final class ServerScannerSettings
{
    public function __construct(public readonly Server $server) {}

    /**
     * Scanner limits: Livewire property => [settings column, allowed values, audit action, saved message].
     *
     * @return array<string, array{0: string, 1: list<string>, 2: string, 3: string}>
     */
    public function limits(): array
    {
        $strings = fn (array $values): array => array_map('strval', $values);

        return [
            'scannerMemoryMb' => ['image_scan_memory_mb', $strings(ScannerCommands::memoryOptionsMb($this->server)), 'image_scanner_memory_changed', 'Scanner memory limit saved. It applies to the next scan.'],
            'scannerSyftTimeout' => ['image_scan_syft_timeout', $strings(ServerSetting::IMAGE_SCAN_TIMEOUT_OPTIONS_SECONDS), 'image_scanner_syft_timeout_changed', 'Syft time limit saved. It applies to the next scan.'],
            'scannerGrypeTimeout' => ['image_scan_grype_timeout', $strings(ServerSetting::IMAGE_SCAN_TIMEOUT_OPTIONS_SECONDS), 'image_scanner_grype_timeout_changed', 'Grype time limit saved. It applies to the next scan.'],
            'scannerCpus' => ['image_scan_cpus', $strings(ScannerCommands::cpuOptions($this->server)), 'image_scanner_cpus_changed', 'Scanner CPU limit saved. It applies to the next scan.'],
            'rescanDays' => ['image_rescan_days', $strings(ServerSetting::IMAGE_RESCAN_DAYS_OPTIONS), 'image_rescan_days_changed', 'Rescan frequency saved.'],
        ];
    }

    /**
     * The current value of each limit, by Livewire property.
     *
     * @return array<string, string>
     */
    public function limitValues(): array
    {
        $values = [];
        foreach ($this->limits() as $property => [$column]) {
            $values[$property] = (string) $this->server->settings->{$column};
        }

        return $values;
    }

    /**
     * @return array{rules: array<string, list<mixed>>, messages: array<string, string>}
     */
    public function limitValidation(string $property): array
    {
        return [
            'rules' => [$property => ['required', Rule::in($this->limits()[$property][1])]],
            'messages' => [$property.'.in' => 'Choose one of the listed values. Values that are more than this server has are not allowed.'],
        ];
    }

    /**
     * Saves a validated limit and returns the saved message. Throws when the server is managed by another instance.
     */
    public function saveLimit(string $property, string $value): string
    {
        [$column, , $action, $message] = $this->limits()[$property];
        SetServerImageScanning::ensureManagedHere($this->server);
        $this->server->settings->update([$column => $value]);
        $this->audit($action);

        return $message;
    }

    /**
     * Deletes the scanner data on the server. Returns the refusal message when a scan or a scanner update runs.
     */
    public function deleteScannerData(): ?string
    {
        $lock = ScanImage::serverLock($this->server);
        try {
            SetServerImageScanning::ensureManagedHere($this->server);
            if (! ScanImage::acquireServerLock($lock, $this->server, 0)) {
                return 'A scan or a scanner update is running on this server. Try again when it is complete.';
            }
            $commands = new ScannerCommands($this->server, Str::lower(Str::random(24)));
            instant_remote_process($commands->deleteScannerData(), $this->server, throwError: true, timeout: 120);
            PrepareImageScannerJob::forget($this->server);
            // Records the server as empty, so the page can hide the delete action until the data comes back.
            Cache::put(PrepareImageScannerJob::diskUsedCacheKey($this->server), 0, now()->addDays(7));
            $this->audit('image_scanner_data_deleted');

            return null;
        } finally {
            $lock->release();
        }
    }

    public function audit(string $action): void
    {
        auditLog("ui.server.{$action}", [
            'team_id' => $this->server->team_id,
            'server_uuid' => $this->server->uuid,
            'server_name' => $this->server->name,
        ]);
    }

    /**
     * Listbox options for the values that fit the server. A saved value that no longer fits stays in the list, marked,
     * so the field does not show an empty value; it cannot be saved again.
     *
     * @param  list<int|float>  $allowed
     * @return list<array{value: string, label: string}>
     */
    private static function listboxOptions(array $allowed, int|float $current, \Closure $label): array
    {
        $values = in_array($current, $allowed) ? $allowed : [...$allowed, $current];
        sort($values);

        return array_map(fn (int|float $value): array => [
            'value' => (string) $value,
            'label' => $label($value).(in_array($value, $allowed) ? '' : ' (more than this server has)'),
        ], $values);
    }

    /**
     * The render() data of the Livewire component.
     *
     * @return array<string, mixed>
     */
    public function viewData(): array
    {
        $server = $this->server;
        $state = Cache::get(PrepareImageScannerJob::stateCacheKey($server));
        $builtAt = Cache::get(PrepareImageScannerJob::builtAtCacheKey($server));
        $failedStep = Cache::get(PrepareImageScannerJob::failedStepCacheKey($server));
        $diskUsed = PrepareImageScannerJob::diskUsedBytes($server);

        return [
            'enabled' => (bool) $server->settings->is_image_scan_enabled,
            'memoryLimit' => formatBytes($server->settings->image_scan_memory_mb * 1024 * 1024, 0),
            'memoryOptions' => self::listboxOptions(
                ScannerCommands::memoryOptionsMb($server),
                (int) $server->settings->image_scan_memory_mb,
                fn (int $mb): string => formatBytes($mb * 1024 * 1024, 0),
            ),
            'timeoutOptions' => array_map(
                fn (int $seconds) => ['value' => (string) $seconds, 'label' => ($seconds / 60).' minutes'],
                ServerSetting::IMAGE_SCAN_TIMEOUT_OPTIONS_SECONDS,
            ),
            'cpuOptions' => self::listboxOptions(
                ScannerCommands::cpuOptions($server),
                (float) $server->settings->image_scan_cpus,
                fn (float $cpus): string => $cpus.' '.str('CPU')->plural($cpus > 1 ? 2 : 1),
            ),
            'rescanOptions' => array_map(fn (int $days) => ['value' => (string) $days, 'label' => match ($days) {
                0 => 'Never (only at deployments)',
                1 => 'Every day',
                7 => 'Every week',
                14 => 'Every 2 weeks',
                default => "Every {$days} days",
            }], ServerSetting::IMAGE_RESCAN_DAYS_OPTIONS),
            'prepareState' => is_string($state) ? $state : null,
            'failedStep' => is_string($failedStep) ? $failedStep : null,
            'registries' => collect(array_keys(config('constants.image_scan.images')))
                ->map(fn (string $tool) => ImageRef::parse(ScannerCommands::image($tool))->registry)
                ->unique()
                ->implode(', '),
            'diskUsed' => $diskUsed !== null ? formatBytes($diskUsed, 1) : null,
            // Hide the delete action only when the server is known to be empty. Missing cache data can still mean data on disk.
            'hasScannerData' => is_string($state) || $diskUsed !== 0,
            'toolVersions' => collect(['syft' => 'Syft', 'grype' => 'Grype', 'regctl' => 'regctl'])
                ->map(fn (string $name, string $tool) => $name.' '.config("constants.image_scan.images.{$tool}.version"))
                ->implode(', '),
            'builtAt' => is_string($builtAt) ? CarbonImmutable::parse($builtAt) : null,
            'cpuLimit' => ScannerCommands::cpus($server),
        ];
    }
}
