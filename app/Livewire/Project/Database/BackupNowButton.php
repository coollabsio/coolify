<?php

namespace App\Livewire\Project\Database;

use App\Livewire\Concerns\ManagesDatabaseBackup;
use App\Models\ScheduledDatabaseBackup;
use App\Traits\ListensToTeamChannel;
use Illuminate\Contracts\View\View;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Auth;
use Livewire\Component;

/**
 * The "Back up now" button of a backup schedule. It follows the live database status in its own
 * component: a status request of the schedule form would send its unsaved fields and hide its unsaved bar.
 */
class BackupNowButton extends Component
{
    use AuthorizesRequests;
    use ListensToTeamChannel;
    use ManagesDatabaseBackup;

    public ScheduledDatabaseBackup $backup;

    public ?string $status = null;

    public function getListeners(): array
    {
        $listeners = [
            'databaseUpdated' => 'refreshStatus',
        ];

        $user = Auth::user();
        if (! $user) {
            return $listeners;
        }

        $listeners["echo-private:user.{$user->id},DatabaseStatusChanged"] = 'refreshStatus';

        return [
            ...$listeners,
            ...$this->teamChannelListeners([
                'ServiceChecked' => 'refreshStatus',
                'ServiceStatusChanged' => 'refreshStatus',
            ]),
        ];
    }

    public function mount(): void
    {
        $this->authorize('view', $this->backup->database);
        $this->refreshStatus();
    }

    public function hydrate(): void
    {
        // Livewire restores a deleted backup as an empty model; status events can arrive after the delete.
        if (! $this->backup->exists) {
            $this->skipRender();
        }
    }

    public function refreshStatus(): void
    {
        $database = $this->backup->database;
        if (! $database) {
            return;
        }

        $this->status = $database->refresh()->status;
    }

    public function backupNow(): mixed
    {
        try {
            $this->refreshStatus();

            return $this->queueDatabaseBackup($this->backup);
        } catch (\Throwable $e) {
            return handleError($e, $this);
        }
    }

    public function render(): View
    {
        return view('livewire.project.database.backup-now-button');
    }
}
