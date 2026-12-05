<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Crypt;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * Encrypts the workload revision configuration at rest. A stack service command can hold
 * interpolated secrets, such as generated passwords. An encrypted value is no JSON, so the
 * column becomes text. A row that holds valid JSON is plain and gets encrypted, so the
 * migration can run again.
 */
return new class extends Migration
{
    public function up(): void
    {
        if (Schema::getColumnType('node_workload_revisions', 'configuration') !== 'text') {
            Schema::table('node_workload_revisions', function (Blueprint $table) {
                $table->text('configuration')->change();
            });
        }

        DB::table('node_workload_revisions')->select(['id', 'configuration'])->chunkById(200, function ($revisions) {
            foreach ($revisions as $revision) {
                if (! is_string($revision->configuration) || ! json_validate($revision->configuration)) {
                    continue;
                }

                DB::table('node_workload_revisions')
                    ->where('id', $revision->id)
                    ->update(['configuration' => Crypt::encryptString($revision->configuration)]);
            }
        });
    }

    public function down(): void
    {
        DB::table('node_workload_revisions')->select(['id', 'configuration'])->chunkById(200, function ($revisions) {
            foreach ($revisions as $revision) {
                if (! is_string($revision->configuration) || json_validate($revision->configuration)) {
                    continue;
                }

                DB::table('node_workload_revisions')
                    ->where('id', $revision->id)
                    ->update(['configuration' => Crypt::decryptString($revision->configuration)]);
            }
        });

        if (DB::getDriverName() === 'pgsql') {
            DB::statement('ALTER TABLE node_workload_revisions ALTER COLUMN configuration TYPE json USING configuration::json');

            return;
        }

        Schema::table('node_workload_revisions', function (Blueprint $table) {
            $table->json('configuration')->change();
        });
    }
};
