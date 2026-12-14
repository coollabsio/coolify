<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * A Node can run more than one replica of a workload (decision 0042, 2026-12-14). A placement is
     * `(workload, Node, instance)`, and the desired set of a Node has one entry for each placement.
     * Instance 1 keeps the names and the set ID of a single replica.
     */
    public function up(): void
    {
        Schema::table('node_workload_nodes', function (Blueprint $table) {
            $table->unsignedSmallInteger('instance')->default(1);
            $table->dropPrimary();
            $table->primary(['node_workload_id', 'node_id', 'instance']);
        });

        Schema::table('node_workload_set_entries', function (Blueprint $table) {
            $table->unsignedSmallInteger('instance')->default(1);
            $table->dropUnique(['node_id', 'node_workload_id']);
            $table->unique(['node_id', 'node_workload_id', 'instance']);
        });
    }

    public function down(): void
    {
        Schema::table('node_workload_set_entries', function (Blueprint $table) {
            $table->dropUnique(['node_id', 'node_workload_id', 'instance']);
            $table->unique(['node_id', 'node_workload_id']);
            $table->dropColumn('instance');
        });

        Schema::table('node_workload_nodes', function (Blueprint $table) {
            $table->dropPrimary();
            $table->primary(['node_workload_id', 'node_id']);
            $table->dropColumn('instance');
        });
    }
};
