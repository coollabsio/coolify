<?php

namespace App\Actions\Database;

use App\Enums\AccessLevel;
use App\Models\S3Storage;
use App\Models\ScheduledDatabaseBackup;
use App\Models\User;
use App\Services\Access\AccessResolver;
use Exception;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Support\Collection;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the form of a database backup schedule, with the checks of saveFormToModel() and customValidate() of
 * Livewire\Project\Database\BackupEdit, which calls it, like the Svelte backup pages (Web\Settings\BackupController,
 * Web\Database\DatabaseBackupsController).
 * The caller authorizes `manageBackups` on the database of the schedule.
 */
class SaveDatabaseBackupSchedule
{
    use AsAction;

    /**
     * The #[Validate] rules of BackupEdit, in the field names of the model.
     *
     * @return array<string, list<string>>
     */
    public static function rules(): array
    {
        return [
            'enabled' => ['required', 'boolean'],
            'frequency' => ['required', 'string'],
            'database_backup_retention_amount_locally' => ['required', 'integer'],
            'database_backup_retention_days_locally' => ['required', 'integer'],
            'database_backup_retention_max_storage_locally' => ['required', 'numeric', 'min:0'],
            'database_backup_retention_amount_s3' => ['required', 'integer'],
            'database_backup_retention_days_s3' => ['required', 'integer'],
            'database_backup_retention_max_storage_s3' => ['required', 'numeric', 'min:0'],
            'save_s3' => ['required', 'boolean'],
            'disable_local_backup' => ['required', 'boolean'],
            's3_storage_ids' => ['array'],
            'databases_to_backup' => ['nullable', 'string'],
            'dump_all' => ['required', 'boolean'],
            'timeout' => ['required', 'int', 'min:60', 'max:36000'],
            'missing_backup_notification_days' => ['required', 'integer', 'min:0', 'max:365'],
        ];
    }

    /**
     * The S3 destinations, save_s3, and disable_local_backup after the S3 checks of the last handle(), or null when
     * it failed before them. Livewire BackupEdit shows these values in its form, like customValidate() did.
     *
     * @var array{s3_storage_ids: list<int>, save_s3: bool, disable_local_backup: bool}|null
     */
    public ?array $normalized = null;

    /** Whether the last handle() passed the rules (Livewire validate() then clears the error bag of the form). */
    public bool $validated = false;

    /**
     * Returns the names of the changed fields for the audit log. A rejected save leaves the model unchanged.
     *
     * The checks run in the order of BackupEdit::saveFormToModel() and customValidate(): the database names, the S3
     * destinations, the cron expression, then the rules, then the team-wide access for a new S3 destination.
     *
     * @param  array<string, mixed>  $input  the keys of rules()
     *
     * @throws ValidationException|AuthorizationException|Exception
     */
    public function handle(ScheduledDatabaseBackup $backup, array $input, User $user): array
    {
        $this->normalized = null;
        $this->validated = false;
        try {
            return $this->save($backup, $input, $user);
        } catch (\Throwable $e) {
            // A rejected save must not leave form values on the model.
            $backup->refresh();

            throw $e;
        }
    }

    /**
     * @param  array<string, mixed>  $input
     * @return array<int, string>
     */
    private function save(ScheduledDatabaseBackup $backup, array $input, User $user): array
    {
        // Validate databases_to_backup to prevent command injection, including MongoDB's "db:col1,col2|db2:col3".
        $databases = $input['databases_to_backup'] ?? null;
        if (is_string($databases) && filled($databases)) {
            validateDatabasesBackupInput($databases);
        }

        // Only usable S3 storages of the database's team can be destinations; others are dropped.
        $saveS3 = (bool) ($input['save_s3'] ?? false);
        $disableLocalBackup = (bool) ($input['disable_local_backup'] ?? false);
        $availableIds = self::availableS3StorageIds($backup);
        $storageIds = collect(is_array($input['s3_storage_ids'] ?? null) ? $input['s3_storage_ids'] : [])
            ->filter(fn ($id): bool => is_int($id) || (is_string($id) && ctype_digit($id)))
            ->map(fn ($id): int => (int) $id)
            ->filter(fn (int $id): bool => $availableIds->contains($id))
            ->unique()
            ->values();
        $this->normalized = ['s3_storage_ids' => $storageIds->all(), 'save_s3' => $saveS3, 'disable_local_backup' => $disableLocalBackup];
        if ($availableIds->isEmpty()) {
            $saveS3 = $this->normalized['save_s3'] = false;
        } elseif ($saveS3 && $storageIds->isEmpty()) {
            throw ValidationException::withMessages(['s3_storage_ids' => 'Select at least one usable S3 storage.']);
        }
        if ($disableLocalBackup && ! $saveS3) {
            $disableLocalBackup = $this->normalized['disable_local_backup'] = false;
        }

        $frequency = $input['frequency'] ?? null;
        if (is_string($frequency) && ! validate_cron_expression($frequency)) {
            throw new Exception('Invalid Cron / Human expression');
        }

        $validated = Validator::make([...$input, 'save_s3' => $saveS3, 'disable_local_backup' => $disableLocalBackup, 's3_storage_ids' => $storageIds->all()], self::rules())->validate();
        $this->validated = true;

        $backup->enabled = (bool) $validated['enabled'];
        $backup->frequency = $validated['frequency'];
        $backup->database_backup_retention_amount_locally = (int) $validated['database_backup_retention_amount_locally'];
        $backup->database_backup_retention_days_locally = (int) $validated['database_backup_retention_days_locally'];
        $backup->database_backup_retention_max_storage_locally = (float) $validated['database_backup_retention_max_storage_locally'];
        $backup->database_backup_retention_amount_s3 = (int) $validated['database_backup_retention_amount_s3'];
        $backup->database_backup_retention_days_s3 = (int) $validated['database_backup_retention_days_s3'];
        $backup->database_backup_retention_max_storage_s3 = (float) $validated['database_backup_retention_max_storage_s3'];
        $backup->save_s3 = $saveS3;
        $backup->disable_local_backup = $disableLocalBackup;
        $backup->databases_to_backup = $validated['databases_to_backup'] ?? null;
        $backup->dump_all = (bool) $validated['dump_all'];
        $backup->timeout = (int) $validated['timeout'];
        $backup->missing_backup_notification_days = (int) $validated['missing_backup_notification_days'];

        // The team of the schedule, because the instance database has no environment to read it from.
        if ($backup->newS3StorageIds($storageIds, $saveS3)->isNotEmpty()
            && ! app(AccessResolver::class)->allowsTeamWide($user, AccessLevel::Write, (int) $backup->team_id)) {
            throw new AuthorizationException('You need write access on the whole team to add an S3 storage to this backup.');
        }

        $changedFields = auditChangedFields($backup);
        $backup->save();

        $previousStorageIds = $backup->s3Storages()->pluck('s3_storages.id')->sort()->values()->all();
        $backup->syncS3Storages($storageIds->all());
        if ($previousStorageIds !== $storageIds->sort()->values()->all()) {
            $changedFields[] = 's3_storages';
        }

        return $changedFields;
    }

    /**
     * The S3 storages of the database's team that the schedule can use: the usable ones and the current destinations
     * (they stay selectable while unusable, so saving other settings does not remove them).
     *
     * @return Collection<int, int>
     */
    public static function availableS3StorageIds(ScheduledDatabaseBackup $backup): Collection
    {
        $teamId = $backup->database?->team()?->id;
        if ($teamId === null) {
            return collect();
        }

        return self::availableS3StorageIdsForTeam($teamId, $backup->selectedS3Storages()->pluck('id')->all());
    }

    /**
     * The S3 storages of a team that a schedule can use: the usable ones and the selected ones.
     *
     * @param  array<int, int>  $selectedIds
     * @return Collection<int, int>
     */
    public static function availableS3StorageIdsForTeam(int $teamId, array $selectedIds = []): Collection
    {
        return S3Storage::query()
            ->where('team_id', $teamId)
            ->where(fn (Builder $query) => $query->where('is_usable', true)->orWhereIn('id', $selectedIds))
            ->pluck('id');
    }
}
