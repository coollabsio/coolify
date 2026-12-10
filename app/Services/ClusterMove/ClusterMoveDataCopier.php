<?php

namespace App\Services\ClusterMove;

use App\Actions\Node\BackupNodeVolume;
use App\Actions\Node\CreateNodeVolume;
use App\Actions\Node\ImportNodeDatabase;
use App\Actions\Node\SendFluxCommand;
use App\Models\ClusterMove;
use App\Models\Node;
use App\Models\NodeVolume;
use App\Models\NodeWorkload;
use App\Models\Server;
use App\Traits\StagesCloneArchives;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Client\ConnectionException;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Validator;
use Illuminate\Support\Sleep;
use Illuminate\Support\Str;
use RuntimeException;

/**
 * Copies the data of a v4 resource into the volumes of its cluster resource (decision 0041). Each
 * volume goes as a gzip `tar` archive from the v4 server through SSH to the Coolify host, and from
 * there through a one-time Flux download to `volume.import.v1` on the Node, which empties the volume
 * and unpacks the archive. Each pass copies all data again.
 */
final class ClusterMoveDataCopier
{
    use StagesCloneArchives;

    public const POLL_SECONDS = 2;

    /** The longest time that one volume may take on the Node. */
    public const IMPORT_SECONDS = 3 * 3600;

    /**
     * The archive of one volume, directly in the directory that Flux serves (FluxRuntime). Flux runs
     * as www-data and must read it, so no subdirectory that a worker of another user creates.
     */
    private static function archive(ClusterMove $move, NodeVolume $volume): string
    {
        return storage_path('app/upload/imports/move-'.$move->uuid.'-'.$volume->uuid.'.tar.gz');
    }

    /** Deletes the archives that a stopped worker left. */
    public static function deleteArchives(ClusterMove $move): void
    {
        File::delete(File::glob(storage_path('app/upload/imports/move-'.$move->uuid.'-*.tar.gz')));
    }

    /**
     * @param  callable(string): void  $progress  Gets a line for the move log.
     */
    public function copy(ClusterMove $move, Model $resource, NodeWorkload $workload, callable $progress): void
    {
        $server = $resource->destination?->server;
        if (! $server instanceof Server) {
            throw new RuntimeException('The v4 resource has no server.');
        }
        $volumes = $workload->volumes()->whereNull('detached_at')->with('node')->get()->keyBy('mount_path');
        foreach (ClusterMoveMapper::dataSources($resource) as $source) {
            $volume = $volumes->get((string) CreateNodeVolume::normalizeMountPath($source['mount_path']));
            if (! $volume instanceof NodeVolume || ! $volume->node instanceof Node) {
                throw new RuntimeException("The cluster resource has no volume for {$source['mount_path']}.");
            }
            $progress("Copying {$source['mount_path']}.");
            $this->copyVolume($move, $server, $source, $volume);
        }
    }

    /** @param  array{name: string, source: string, host_path: bool, mount_path: string}  $source */
    private function copyVolume(ClusterMove $move, Server $server, array $source, NodeVolume $volume): void
    {
        $archive = self::archive($move, $volume);
        $remoteDirectory = null;
        $transferId = null;
        try {
            $remoteDirectory = $this->createCloneArchiveDirectory($server, 'move-'.$move->uuid);
            $mount = escapeshellarg($source['source'].':/source:ro');
            $clone = escapeshellarg($remoteDirectory.':/clone');
            instant_remote_process([
                "docker run --rm -v {$mount} -v {$clone} alpine sh -c 'cd /source && tar czf /clone/volume.tar.gz .'",
            ], $server);
            instant_scp_from_server($remoteDirectory.'/volume.tar.gz', $archive, $server);
            if (! is_file($archive)) {
                throw new RuntimeException("The data of {$source['mount_path']} did not arrive on the Coolify host.");
            }
            $size = (int) filesize($archive);
            $sha256 = (string) hash_file('sha256', $archive);
            $transferId = 'move-'.Str::lower(Str::random(32));
            ImportNodeDatabase::registerTransfer($transferId, $volume->node, $archive, $size, $sha256);
            $this->import($volume, [
                'server_id' => $volume->node->uuid,
                'restore_id' => 'move-'.Str::lower(Str::random(24)),
                'volume_name' => $volume->podmanName(),
                'transfer_id' => $transferId,
                'sha256' => $sha256,
                'archive_bytes' => $size,
                'compression' => 'gzip',
            ]);
        } finally {
            if ($transferId !== null) {
                ImportNodeDatabase::deleteTransfer($transferId);
            }
            File::delete($archive);
            $this->removeCloneArchiveDirectory($server, $remoteDirectory);
        }
    }

    /** @param  array<string, mixed>  $request */
    private function import(NodeVolume $volume, array $request): void
    {
        $deadline = now()->addSeconds(self::IMPORT_SECONDS);
        $connectionErrors = 0;
        while (true) {
            if (now()->gte($deadline)) {
                throw new RuntimeException('The data copy to the server did not finish in time.');
            }
            try {
                $state = self::send($request);
                $connectionErrors = 0;
            } catch (ConnectionException) {
                if (++$connectionErrors >= 5) {
                    throw new RuntimeException('Coolify cannot reach Flux.');
                }
                Sleep::for(self::POLL_SECONDS)->seconds();

                continue;
            }
            if ($state['state'] === 'succeeded') {
                return;
            }
            if ($state['state'] === 'failed') {
                throw new RuntimeException('The server could not write the data of the volume: '.($state['error'] !== '' ? $state['error'] : 'Sentinel reported no reason.'));
            }
            Sleep::for(self::POLL_SECONDS)->seconds();
        }
    }

    /**
     * @param  array<string, mixed>  $request
     * @return array{state: string, error: string}
     */
    private static function send(array $request): array
    {
        $commandId = (string) Str::uuid();
        $data = SendFluxCommand::run('volume.import', [...$request, 'command_id' => $commandId]);
        $validator = Validator::make($data, [
            'command_id' => ['required', 'string', 'in:'.$commandId],
            'state' => ['required', 'in:running,succeeded,failed'],
            'error' => ['nullable', 'string', 'max:4000'],
        ]);
        if ($validator->fails()) {
            throw new RuntimeException('Flux returned an invalid volume import state.');
        }

        return ['state' => (string) $data['state'], 'error' => BackupNodeVolume::redactUrls((string) ($data['error'] ?? ''))];
    }
}
