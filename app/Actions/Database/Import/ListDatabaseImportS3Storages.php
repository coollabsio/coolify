<?php

namespace App\Actions\Database\Import;

use App\Models\S3Storage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Gate;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The usable storages of the team of the database for "Restore from storage" (ImportForm::loadAvailableS3Storages()).
 * Livewire ImportForm and Web\Database\DatabaseImportController use this action. The caller authorizes `view`.
 * The list is empty for a user who cannot use the credentials of the team.
 */
class ListDatabaseImportS3Storages
{
    use AsAction;

    /**
     * @return list<array{id: int, name: string|null, description: string|null}>
     */
    public function handle(Model $resource): array
    {
        $teamId = $resource->team()?->id;
        if ($teamId === null || Gate::denies('useTeamCredentials', $resource)) {
            return [];
        }

        try {
            return S3Storage::ownedByCurrentTeamAPI($teamId, ['id', 'name', 'description'])
                ->where('is_usable', true)
                ->get()
                ->map(fn ($s) => ['id' => $s->id, 'name' => $s->name, 'description' => $s->description])
                ->values()
                ->all();
        } catch (\Throwable) {
            return [];
        }
    }
}
