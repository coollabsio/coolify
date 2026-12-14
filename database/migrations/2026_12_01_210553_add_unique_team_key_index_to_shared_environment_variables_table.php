<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

return new class extends Migration
{
    private const INDEX = 'shared_environment_variables_team_key_unique';

    /**
     * Team variables have no project, environment, or server, and NULLs do not match in a unique index,
     * so the older indexes never stopped two parallel requests from adding the same team key.
     * Of each duplicate key, the most recently changed variable keeps the key. The other copies are
     * renamed to KEY_DUPLICATE_<id>, so no value is lost and the user can check and delete them.
     *
     * A failed migration also stops every later migration, so this one must not fail on data: the table
     * is locked against writes until the index exists, and each new name is checked to be free. If the
     * index still cannot be added, the migration logs it and finishes; the renames lose no data.
     */
    public function up(): void
    {
        if (DB::getDriverName() === 'pgsql') {
            // Laravel runs the migration in a transaction, so the lock is held until the index exists.
            DB::statement('LOCK TABLE shared_environment_variables IN SHARE ROW EXCLUSIVE MODE');
        }

        $duplicates = DB::table('shared_environment_variables')
            ->where('type', 'team')
            ->select('team_id', 'key')
            ->groupBy('team_id', 'key')
            ->havingRaw('count(*) > 1')
            ->get();

        foreach ($duplicates as $duplicate) {
            $copies = DB::table('shared_environment_variables')
                ->where('type', 'team')
                ->where('team_id', $duplicate->team_id)
                ->where('key', $duplicate->key)
                // Postgres sorts NULL first in a descending order, so a row without a time must not count as the newest.
                ->orderByRaw('updated_at is null')
                ->orderByDesc('updated_at')
                ->orderByDesc('id')
                ->pluck('id')
                ->slice(1);

            foreach ($copies as $id) {
                DB::table('shared_environment_variables')
                    ->where('id', $id)
                    ->update(['key' => $this->freeKey($duplicate->team_id, $duplicate->key, $id)]);
            }
        }

        try {
            // A savepoint, because a failed statement stops the rest of a Postgres transaction.
            DB::transaction(fn () => DB::statement('CREATE UNIQUE INDEX IF NOT EXISTS '.self::INDEX." ON shared_environment_variables (team_id, key) WHERE type = 'team'"));
        } catch (QueryException $exception) {
            // Without the index, the instance works as before; a stopped migration would block every later one.
            // A log file that cannot be written must not stop the migration either.
            rescue(fn () => Log::warning('Could not add the unique index of team shared variable keys.', ['error' => $exception->getMessage()]), report: false);
        }
    }

    /**
     * KEY_DUPLICATE_<id>, else KEY_DUPLICATE_<id>_2, _3, ... The suffix is never cut, so each try is a
     * different name and the search ends, because a team has a limited number of keys. Keys saved before
     * key validation can have multibyte characters, so the cut counts characters, not bytes.
     */
    private function freeKey(int $teamId, string $key, int $id): string
    {
        for ($try = 1; ; $try++) {
            $suffix = $try === 1 ? "_DUPLICATE_{$id}" : "_DUPLICATE_{$id}_{$try}";
            $candidate = mb_substr($key, 0, 255 - strlen($suffix)).$suffix;

            $taken = DB::table('shared_environment_variables')
                ->where('type', 'team')
                ->where('team_id', $teamId)
                ->where('key', $candidate)
                ->exists();

            if (! $taken) {
                return $candidate;
            }
        }
    }

    public function down(): void
    {
        DB::statement('DROP INDEX IF EXISTS '.self::INDEX);
    }
};
