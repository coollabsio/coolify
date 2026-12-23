<?php

use Illuminate\Support\Facades\DB;

it('continues the audit migration when one optional index cannot be created', function (string $columns, string $expectedIndex) {
    if (DB::getDriverName() !== 'pgsql') {
        $this->markTestSkipped('Concurrent audit indexes are PostgreSQL only.');
    }

    // Omit the columns needed by one index. The temporary table hides the real audit log.
    DB::statement("CREATE TEMP TABLE audit_events ($columns)");
    try {
        $migration = require database_path('migrations/2026_12_19_120000_index_audit_events_for_user_deletion.php');
        $migration->up();

        expect(DB::selectOne('SELECT to_regclass(?) IS NOT NULL AS present', ["pg_temp.$expectedIndex"])->present)->toBeTrue();
    } finally {
        DB::statement('DROP TABLE pg_temp.audit_events');
    }
})->with([
    'actor index fails' => ['metadata json', 'idx_audit_events_user_references'],
    'reference index fails' => ['id bigint, actor_type text, actor_id bigint', 'idx_audit_events_user_actor'],
]);
