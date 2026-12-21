<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\QueryException;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

return new class extends Migration
{
    public $withinTransaction = false;

    public function up(): void
    {
        if (DB::getDriverName() !== 'pgsql') {
            return;
        }

        $indexes = [
            // Deletion looks across all teams. The existing actor index starts with team_id.
            'idx_audit_events_user_actor' => "ON audit_events (actor_id, id) WHERE actor_type = 'user'",
            // Match the JSON containment predicates without indexing unrelated audit metadata.
            'idx_audit_events_user_references' => "ON audit_events USING gin (
                ((metadata->'member_id')::jsonb) jsonb_path_ops,
                ((metadata->'target_user_id')::jsonb) jsonb_path_ops,
                ((metadata->'deleted_user_id')::jsonb) jsonb_path_ops
            ) WHERE metadata->'member_id' IS NOT NULL
                 OR metadata->'target_user_id' IS NOT NULL
                 OR metadata->'deleted_user_id' IS NOT NULL",
        ];

        foreach ($indexes as $name => $definition) {
            try {
                DB::statement("CREATE INDEX CONCURRENTLY IF NOT EXISTS $name $definition");
            } catch (QueryException $exception) {
                rescue(fn () => Log::warning("Could not create optional audit index $name.", [
                    'sqlstate' => $exception->getCode(),
                ]), report: false);
            }
        }
    }

    public function down(): void
    {
        if (DB::getDriverName() !== 'pgsql') {
            return;
        }

        DB::statement('DROP INDEX CONCURRENTLY IF EXISTS idx_audit_events_user_references');
        DB::statement('DROP INDEX CONCURRENTLY IF EXISTS idx_audit_events_user_actor');
    }
};
