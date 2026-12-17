<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * Automatic failover of cluster workloads (decision 0039). Every cluster application and stack
 * starts with failover on; a workload with volume data, a database, and a preview never fail over.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->boolean('is_failover_enabled')->default(true);
        });
        Schema::table('node_stacks', function (Blueprint $table) {
            $table->boolean('is_failover_enabled')->default(true);
        });
        Schema::table('node_clusters', function (Blueprint $table) {
            $table->unsignedInteger('failover_delay_seconds')->default(120);
            $table->boolean('is_failover_paused')->default(false);
        });
        Schema::table('nodes', function (Blueprint $table) {
            $table->string('failover_state')->nullable();
            $table->timestamp('failover_started_at')->nullable();
        });
        Schema::table('node_builds', function (Blueprint $table) {
            $table->foreignId('failover_source_node_id')->nullable()->constrained('nodes')->nullOnDelete();
        });
    }

    public function down(): void
    {
        Schema::table('node_builds', function (Blueprint $table) {
            $table->dropConstrainedForeignId('failover_source_node_id');
        });
        Schema::table('nodes', function (Blueprint $table) {
            $table->dropColumn(['failover_state', 'failover_started_at']);
        });
        Schema::table('node_clusters', function (Blueprint $table) {
            $table->dropColumn(['failover_delay_seconds', 'is_failover_paused']);
        });
        Schema::table('node_stacks', function (Blueprint $table) {
            $table->dropColumn('is_failover_enabled');
        });
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn('is_failover_enabled');
        });
    }
};
