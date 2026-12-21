<?php

namespace App\Livewire\Project\Database;

use App\Models\ScheduledDatabaseBackup;
use App\Models\ScheduledDatabaseBackupExecution;
use App\Models\ServiceDatabase;
use App\Traits\ListensToTeamChannel;
use App\Traits\PreparesBackupDownloads;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Collection;
use Livewire\Component;

class BackupExecutions extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use PreparesBackupDownloads;

    public ?ScheduledDatabaseBackup $backup = null;

    public $database;

    public ?Collection $executions;

    public int $executions_count = 0;

    public int $skip = 0;

    public int $defaultTake = 10;

    public bool $showNext = false;

    public bool $showPrev = false;

    public int $currentPage = 1;

    public $setDeletableBackup;

    public $delete_backup_s3 = false;

    public $delete_backup_sftp = false;

    /**
     * @var array{known: array<int, string>, locked: array<int, string>}|null
     */
    private ?array $messageRedactionSecrets = null;

    public function getListeners(): array
    {
        return $this->teamChannelListeners([
            'BackupCreated' => 'refreshBackupExecutions',
        ]);
    }

    public function cleanupFailed()
    {
        try {
            $this->authorize('delete', $this->database);
            if ($this->backup) {
                $this->backup->executions()->where('status', 'failed')->delete();
                $this->refreshBackupExecutions();
                $this->dispatch('success', 'Failed backups cleaned up.');
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function cleanupDeleted()
    {
        try {
            $this->authorize('delete', $this->database);
            if ($this->backup) {
                $deletedCount = $this->backup->executions()->where('local_storage_deleted', true)->count();
                if ($deletedCount > 0) {
                    $this->backup->executions()->where('local_storage_deleted', true)->delete();
                    $this->refreshBackupExecutions();
                    $this->dispatch('success', "Cleaned up {$deletedCount} backup entries deleted from local storage.");
                } else {
                    $this->dispatch('info', 'No backup entries found that are deleted from local storage.');
                }
            }
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function deleteBackup($executionId, $password, $selectedActions = [])
    {
        try {
            $this->authorize('delete', $this->database);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }

        if (! verifyPasswordConfirmation($password, $this)) {
            return 'The provided password is incorrect.';
        }

        $execution = $this->backup->executions()->where('id', $executionId)->first();
        if (is_null($execution)) {
            $this->dispatch('error', 'Backup execution not found.');

            return;
        }

        try {
            $deleteFromS3 = in_array('delete_backup_s3', $selectedActions, true);

            if ($execution->filename && ! $execution->local_storage_deleted) {
                $server = $this->backup->server();
                if (! $server) {
                    throw new \RuntimeException('The backup server is unavailable.');
                }

                deleteBackupsLocally($execution->filename, $server, throwError: true);
            }

            if ($deleteFromS3) {
                $execution->deleteS3Copies();
            }

            $execution->delete();
            $this->delete_backup_s3 = false;
            $this->dispatch('success', 'Backup deleted.');
            $this->refreshBackupExecutions();
        } catch (\Exception $e) {
            $this->dispatch('error', 'Failed to delete backup: '.$e->getMessage());

            return false;
        }

        return true;
    }

    protected function authorizeBackupDownload(): void
    {
        $this->authorize('manageBackups', $this->database);
    }

    public function download_file($executionId): void
    {
        try {
            $this->authorizeBackupDownload();
            $execution = $this->backup->executions()->whereKey($executionId)->first();
            if (! $execution) {
                $this->dispatch('error', 'Backup execution not found.');

                return;
            }

            $this->prepareBackupDownload(
                $execution->local_storage_deleted ? null : $this->server(),
                $execution->filename,
                route('download.backup', $execution->id),
            );
        } catch (\Throwable $e) {
            handleError($e, $this);
        }
    }

    public function refreshBackupExecutions(): void
    {
        $this->loadExecutions();
    }

    public function reloadExecutions()
    {
        $this->loadExecutions();
    }

    public function previousPage(?int $take = null)
    {
        if ($take) {
            $this->skip = $this->skip - $take;
        }
        $this->skip = $this->skip - $this->defaultTake;
        if ($this->skip < 0) {
            $this->showPrev = false;
            $this->skip = 0;
        }
        $this->updateCurrentPage();
        $this->loadExecutions();
    }

    public function nextPage(?int $take = null)
    {
        if ($take) {
            $this->skip = $this->skip + $take;
        }
        $this->showPrev = true;
        $this->updateCurrentPage();
        $this->loadExecutions();
    }

    private function loadExecutions()
    {
        if ($this->backup && $this->backup->exists) {
            ['executions' => $executions, 'count' => $count] = $this->backup->executionsPaginated($this->skip, $this->defaultTake);
            $this->executions = $executions;
            $this->executions_count = $count;
        } else {
            $this->executions = collect([]);
            $this->executions_count = 0;
        }
        $this->showMore();
    }

    private function showMore()
    {
        if ($this->executions->count() !== 0) {
            $this->showNext = true;
            if ($this->executions->count() < $this->defaultTake) {
                $this->showNext = false;
            }

            return;
        }
    }

    private function updateCurrentPage()
    {
        $this->currentPage = intval($this->skip / $this->defaultTake) + 1;
    }

    /**
     * The output of an execution of this schedule with secrets hidden.
     * The browser can call this method with any execution id, so the execution must belong to this schedule.
     */
    public function executionMessage(ScheduledDatabaseBackupExecution $execution): ?string
    {
        if (! $this->backup || (int) $execution->scheduled_database_backup_id !== (int) $this->backup->id || ! $this->canReadOutput()) {
            return null;
        }

        return $execution->redactedMessage($this->messageRedactionSecrets ??= ScheduledDatabaseBackupExecution::messageRedactionSecretsFor($this->secretsResource()));
    }

    /**
     * Backup output can contain secrets, so only users who can read the secrets of the database may read it, as in the API.
     */
    public function canReadOutput(): bool
    {
        $resource = $this->secretsResource();

        return $resource && (auth()->user()?->can('viewSensitive', $resource) ?? false);
    }

    /**
     * The secrets of a service database are those of the service or Compose application that has it.
     */
    private function secretsResource(): mixed
    {
        return $this->database instanceof ServiceDatabase ? $this->database->owner() : $this->database;
    }

    public function mount(ScheduledDatabaseBackup $backup)
    {
        $this->backup = $backup;
        $this->database = $backup->database;
        $this->updateCurrentPage();
        $this->loadExecutions();
    }

    protected function server()
    {
        if ($this->database) {
            $server = null;

            if ($this->database instanceof ServiceDatabase) {
                $server = $this->database->server();
            } elseif ($this->database->destination && $this->database->destination->server) {
                $server = $this->database->destination->server;
            }
            if ($server) {
                return $server;
            }
        }

        return null;
    }

    public function render()
    {
        return view('livewire.project.database.backup-executions', [
            's3Downloads' => $this->s3BackupDownloadsEnabled(),
        ]);
    }
}
