<?php

namespace App\Jobs;

use App\Models\LocalPersistentVolume;
use App\Models\Server;
use App\Models\ServiceApplication;
use App\Models\ServiceDatabase;
use App\Traits\StagesCloneArchives;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Str;

class VolumeCloneJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels, StagesCloneArchives;

    /**
     * The mount types of a `local` volume that do not mount storage of the host: a network share or
     * memory. Only these are created again with the driver options of the source volume.
     */
    protected const PORTABLE_MOUNT_TYPES = ['nfs', 'nfs4', 'cifs', 'smb3', 'tmpfs'];

    public int $timeout = 3600;

    public function __construct(
        protected string $sourceVolume,
        protected string $targetVolume,
        protected Server $sourceServer,
        protected ?Server $targetServer,
        protected LocalPersistentVolume $persistentVolume
    ) {
        $this->onQueue('high');
    }

    /**
     * Explicit tags, so Horizon does not compare the models of the job. In a chain, the job is restored
     * with two copies of one server for a clone on the same server, and comparing them fails on PHP 8.4
     * ("Nesting level too deep"), which stops the chain before the copy.
     *
     * @return array<int, string>
     */
    public function tags(): array
    {
        return array_values(array_unique([
            Server::class.':'.$this->sourceServer->id,
            ...($this->targetServer ? [Server::class.':'.$this->targetServer->id] : []),
            LocalPersistentVolume::class.':'.$this->persistentVolume->id,
        ]));
    }

    public function handle(): void
    {
        try {
            if (! $this->targetServer || $this->targetServer->id === $this->sourceServer->id) {
                $this->cloneLocalVolume();
            } else {
                $this->cloneRemoteVolume();
            }
        } catch (\Exception $e) {
            \Log::error("Failed to copy volume data for {$this->sourceVolume}: ".$e->getMessage());
            throw $e;
        }
    }

    protected function cloneLocalVolume(): void
    {
        $srcVol = escapeshellarg($this->sourceVolume);
        $tgtVol = escapeshellarg($this->targetVolume);

        // Same-name local copy is a no-op (used when only the network destination changes).
        if ($this->sourceVolume === $this->targetVolume) {
            return;
        }

        $sourceConfiguration = $this->sourceVolumeConfiguration();
        if ($sourceConfiguration === null) {
            $this->logSkippedMissingSourceVolume();

            return;
        }
        $isHostVolume = $this->isHostVolume($sourceConfiguration);
        $targetConfiguration = $isHostVolume ? ['driver' => 'local', 'options' => []] : $sourceConfiguration;
        $createTargetVolume = $this->createTargetVolumeCommand($targetConfiguration);

        if ($isHostVolume) {
            instant_remote_process([$createTargetVolume], $this->sourceServer);
            $this->rememberTargetVolumeWithoutDriverOptions($targetConfiguration);
            $this->logSkippedHostVolumeCopy($sourceConfiguration);

            return;
        }

        instant_remote_process([
            $createTargetVolume,
            "docker run --rm -v {$srcVol}:/source -v {$tgtVol}:/target alpine sh -c 'cp -a /source/. /target/'",
        ], $this->sourceServer);
        $this->rememberTargetVolumeWithoutDriverOptions($sourceConfiguration);
    }

    protected function cloneRemoteVolume(): void
    {
        $srcVol = escapeshellarg($this->sourceVolume);
        $tgtVol = escapeshellarg($this->targetVolume);
        $sourceConfiguration = $this->sourceVolumeConfiguration();
        if ($sourceConfiguration === null) {
            $this->logSkippedMissingSourceVolume();

            return;
        }
        $isHostVolume = $this->isHostVolume($sourceConfiguration);
        $targetConfiguration = $isHostVolume ? ['driver' => 'local', 'options' => []] : $sourceConfiguration;
        $createTargetVolume = $this->createTargetVolumeCommand($targetConfiguration);

        if ($isHostVolume) {
            instant_remote_process([$createTargetVolume], $this->targetServer);
            $this->rememberTargetVolumeWithoutDriverOptions($targetConfiguration);
            $this->logSkippedHostVolumeCopy($sourceConfiguration);

            return;
        }

        $sourceCloneDir = null;
        $targetCloneDir = null;
        $localTempDir = storage_path('app/tmp/volume-clones/'.Str::uuid()->toString());
        $localArchive = $localTempDir.'/volume-data.tar.gz';

        try {
            File::ensureDirectoryExists($localTempDir, 0755);

            $sourceCloneDir = $this->createCloneArchiveDirectory($this->sourceServer, $this->sourceVolume);
            $srcDir = escapeshellarg($sourceCloneDir);
            instant_remote_process([
                "docker run --rm -v {$srcVol}:/source -v {$srcDir}:/clone alpine sh -c 'cd /source && tar czf /clone/volume-data.tar.gz .'",
            ], $this->sourceServer);

            $targetCloneDir = $this->createCloneArchiveDirectory($this->targetServer, $this->targetVolume);
            $tgtDir = escapeshellarg($targetCloneDir);

            // Coolify host is the intermediary: download from source, upload to target.
            instant_scp_from_server(
                "{$sourceCloneDir}/volume-data.tar.gz",
                $localArchive,
                $this->sourceServer
            );

            instant_scp(
                $localArchive,
                "{$targetCloneDir}/volume-data.tar.gz",
                $this->targetServer
            );

            instant_remote_process([
                $createTargetVolume,
                "docker run --rm -v {$tgtVol}:/target -v {$tgtDir}:/clone alpine sh -c 'cd /target && tar xzf /clone/volume-data.tar.gz'",
            ], $this->targetServer);
            $this->rememberTargetVolumeWithoutDriverOptions($sourceConfiguration);
        } catch (\Exception $e) {
            \Log::error("Failed to clone volume {$this->sourceVolume} to {$this->targetVolume}: ".$e->getMessage());
            throw $e;
        } finally {
            try {
                File::deleteDirectory($localTempDir);
            } catch (\Exception $e) {
                \Log::warning('Failed to clean up local volume clone directory: '.$e->getMessage());
            }

            $this->removeCloneArchiveDirectory($this->sourceServer, $sourceCloneDir);
            $this->removeCloneArchiveDirectory($this->targetServer, $targetCloneDir);
        }
    }

    /**
     * The driver and driver options of the source volume, or null when the source volume does not
     * exist (for example a storage row of a resource that was never deployed, or of a volume that the
     * Compose file no longer has). A copy of a missing volume would make Docker create an empty source
     * volume and an empty target volume, so the clone skips it; the deployment creates the target.
     *
     * @return array{driver: string, options: array<string, string>}|null
     */
    protected function sourceVolumeConfiguration(): ?array
    {
        $output = instant_remote_process([
            'docker volume inspect '.escapeshellarg($this->sourceVolume)." 2>/dev/null || echo '[]'",
        ], $this->sourceServer);
        $inspected = json_decode((string) $output, true);
        if (! is_array($inspected) || ! is_array($inspected[0] ?? null)) {
            return null;
        }
        $volume = $inspected[0];

        $driver = data_get($volume, 'Driver');
        $options = [];
        foreach ((array) data_get($volume, 'Options', []) as $key => $value) {
            // `docker volume create --opt` cuts at the first `=`, so such a name becomes another option on the target.
            if (is_string($key) && str_contains($key, '=')) {
                throw new \RuntimeException("Volume {$this->sourceVolume} has an invalid driver option name.");
            }
            if (is_string($key) && $key !== '' && is_scalar($value)) {
                $options[$key] = (string) $value;
            }
        }

        return [
            'driver' => is_string($driver) && $driver !== '' ? $driver : 'local',
            'options' => $options,
        ];
    }

    /**
     * Creates the target volume with its selected driver and options. The clone of a host volume uses a
     * plain local volume and a name-only Compose declaration, so it never mounts a host folder or device.
     * One `sh -c` line, so the non-root sudo parser only puts sudo in front of it and never changes
     * an option value.
     *
     * @param  array{driver: string, options: array<string, string>}  $configuration
     */
    protected function createTargetVolumeCommand(array $configuration): string
    {
        $command = 'docker volume create';
        if ($configuration['driver'] !== 'local') {
            $command .= ' --driver '.escapeshellarg($configuration['driver']);
        }
        foreach ($configuration['options'] as $key => $value) {
            $command .= ' --opt '.escapeshellarg("{$key}={$value}");
        }
        foreach ($this->composeVolumeLabels() as $key => $value) {
            $command .= ' --label '.escapeshellarg("{$key}={$value}");
        }
        $command .= ' '.escapeshellarg($this->targetVolume);

        return 'sh -c '.escapeshellarg($command);
    }

    /**
     * The labels that Docker Compose puts on a volume it creates. Without the project label, every
     * `docker compose up` of the resource warns that the volume "was not created by Docker Compose".
     * The project is the `--project-name` of the resource: the service UUID for a service, else the
     * resource UUID (a standalone database uses its configuration directory, which is its UUID).
     * The volume key in the generated Compose file is the volume name.
     *
     * @return array<string, string>
     */
    protected function composeVolumeLabels(): array
    {
        $resource = $this->persistentVolume->resource;
        $project = $resource instanceof ServiceApplication || $resource instanceof ServiceDatabase
            ? $resource->service?->uuid
            : $resource?->uuid;

        if (blank($project)) {
            return [];
        }

        return [
            'com.docker.compose.project' => (string) $project,
            'com.docker.compose.volume' => $this->targetVolume,
        ];
    }

    /**
     * A `local` volume that mounts storage of the host: a host folder (`bind` or `rbind` in `o`, with
     * any `type`, as the kernel ignores the type of a bind mount) or a host device or overlay. Copying
     * the data would write into that storage (on the same server, the storage of the source volume
     * itself), so the clone gets an empty Docker-managed volume without copying. The options come from
     * the source server, so every mount that is not a network share or tmpfs counts as host storage.
     *
     * @param  array{driver: string, options: array<string, string>}  $configuration
     */
    protected function isHostVolume(array $configuration): bool
    {
        if ($configuration['driver'] !== 'local') {
            return false;
        }

        $options = $configuration['options'];
        $type = $options['type'] ?? '';
        if ($type === '' && ($options['device'] ?? '') === '') {
            return false;
        }

        $mountOptions = array_map('trim', explode(',', $options['o'] ?? ''));

        return array_intersect(['bind', 'rbind'], $mountOptions) !== []
            || ! in_array($type, self::PORTABLE_MOUNT_TYPES, true);
    }

    protected function logSkippedMissingSourceVolume(): void
    {
        \Log::info("Volume {$this->sourceVolume} does not exist on the source server. Did not create {$this->targetVolume} or copy data.");
    }

    /**
     * @param  array{driver: string, options: array<string, string>}  $configuration
     */
    protected function logSkippedHostVolumeCopy(array $configuration): void
    {
        $device = $configuration['options']['device'] ?? 'unknown';
        \Log::info("Volume {$this->sourceVolume} mounts the host folder or device {$device}. Created independent empty volume {$this->targetVolume} and did not copy the data.");
    }

    /**
     * A target volume without driver options gets the name-only Compose declaration, like any volume
     * that Docker created without the options (see composeRenamedVolumeDeclarationFor()).
     *
     * @param  array{driver: string, options: array<string, string>}  $configuration
     */
    protected function rememberTargetVolumeWithoutDriverOptions(array $configuration): void
    {
        if ($configuration['driver'] !== 'local' || $configuration['options'] !== []) {
            return;
        }
        if ($this->persistentVolume->name !== $this->targetVolume || $this->persistentVolume->ignores_compose_driver_options) {
            return;
        }

        $this->persistentVolume->forceFill(['ignores_compose_driver_options' => true])->saveQuietly();
    }
}
