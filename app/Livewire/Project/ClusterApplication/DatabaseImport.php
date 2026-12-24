<?php

namespace App\Livewire\Project\ClusterApplication;

use App\Actions\Node\ImportNodeDatabase;
use App\Models\NodeWorkload;
use App\Support\ClusterDatabaseImport;
use Closure;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Livewire\Attributes\Locked;
use Livewire\Component;
use Throwable;

/**
 * Import from a file into a cluster database (decision 0034): the v4 import form for a
 * NodeWorkload. The browser uploads the file in chunks to Coolify; Flux serves it one time to the
 * Node. A file in team S3 goes to the Node with a presigned URL.
 */
class DatabaseImport extends Component
{
    use AuthorizesRequests;

    #[Locked]
    public NodeWorkload $workload;

    public bool $dumpAll = false;

    public ?int $s3StorageId = null;

    public string $s3Path = '';

    public ?int $s3FileSize = null;

    /** A file on the server of the database, like the v4 "File path on the server". */
    public string $serverPath = '';

    public ?int $serverFileSize = null;

    public function mount(NodeWorkload $workload): void
    {
        $this->authorize('view', $workload);
        abort_unless(ImportNodeDatabase::supports($workload), 404);
        $this->workload = $workload;
    }

    /** The browser calls this after the last chunk. The staged upload is read from the server. */
    public function uploadFinished(): void
    {
        $this->authorize('update', $this->workload);
        $upload = ImportNodeDatabase::stagedUpload($this->workload);
        if ($upload === null) {
            $this->dispatch('error', 'The uploaded file does not exist. Upload it again.');
        }
    }

    public function discardUpload(): void
    {
        $this->authorize('update', $this->workload);
        ClusterDatabaseImport::discardUpload($this->workload);
    }

    public function runImport(string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        return $this->start(fn () => ClusterDatabaseImport::startUpload($this->workload, $this->dumpAll, auth()->user()));
    }

    public function updatedS3Path(string $value): void
    {
        $this->s3FileSize = null;
        if ($value !== '') {
            $this->s3Path = str($value)->trim()->start('/')->value();
        }
    }

    public function updatedS3StorageId(): void
    {
        $this->s3FileSize = null;
    }

    public function checkS3File(): void
    {
        $this->authorize('update', $this->workload);
        $this->s3FileSize = null;
        try {
            $this->s3FileSize = ClusterDatabaseImport::s3FileSize($this->workload, $this->s3StorageId, $this->s3Path, auth()->user());
            $this->dispatch('success', 'File found in the storage. Size: '.formatBytes($this->s3FileSize));
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());
        }
    }

    public function updatedServerPath(): void
    {
        $this->serverFileSize = null;
        $this->serverPath = trim($this->serverPath);
    }

    public function checkServerFile(): void
    {
        $this->authorize('update', $this->workload);
        $this->serverFileSize = null;
        try {
            [, $this->serverFileSize] = ImportNodeDatabase::inspectHostFile($this->workload, $this->serverPath, auth()->user());
            $this->dispatch('success', 'File found on the server. Size: '.formatBytes($this->serverFileSize));
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());
        }
    }

    public function restoreFromServer(string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        return $this->start(fn () => ClusterDatabaseImport::start($this->workload, ['type' => 'server', 'path' => $this->serverPath, 'dump_all' => $this->dumpAll], auth()->user()));
    }

    public function restoreFromS3(string $password = '', array $selectedActions = []): bool|string
    {
        $this->authorize('update', $this->workload);
        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        return $this->start(fn () => ClusterDatabaseImport::start($this->workload, ['type' => 's3', 's3_storage_id' => (int) $this->s3StorageId, 'path' => $this->s3Path, 'dump_all' => $this->dumpAll], auth()->user()));
    }

    /** @param  Closure(): void  $import */
    private function start(Closure $import): bool
    {
        try {
            $import();
        } catch (Throwable $exception) {
            $this->dispatch('error', $exception->getMessage());

            return false;
        }
        $this->dispatch('success', 'Import queued.');
        // The Backups page shows the import status and polls it while the import runs.
        $this->dispatch('databaseImportQueued')->to(DatabaseBackups::class);
        $this->dispatch('close-modal');

        return true;
    }

    public function render(): View
    {
        return view('livewire.project.cluster-application.database-import', ClusterDatabaseImport::data($this->workload, auth()->user()));
    }
}
