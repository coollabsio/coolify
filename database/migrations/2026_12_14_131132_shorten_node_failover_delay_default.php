<?php

use App\Models\NodeCluster;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The failover delay of a cluster is 30 s by default, not 120 s (decision 0039, amendment of 2026-12-14).
 * Clusters that still have the old default get the new one. A delay that a person changed stays.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_clusters', function (Blueprint $table) {
            $table->unsignedInteger('failover_delay_seconds')->default(30)->change();
        });
        NodeCluster::query()->where('failover_delay_seconds', 120)->update(['failover_delay_seconds' => 30]);
    }

    public function down(): void
    {
        Schema::table('node_clusters', function (Blueprint $table) {
            $table->unsignedInteger('failover_delay_seconds')->default(120)->change();
        });
    }
};
