<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The servers that the user selected for the replicas of a cluster workload (decision 0042).
 * Without a row, Coolify places the replicas on any allowed server of the cluster.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::create('node_workload_selected_nodes', function (Blueprint $table) {
            $table->foreignId('node_workload_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_id')->constrained()->cascadeOnDelete();
            $table->timestamps();
            $table->primary(['node_workload_id', 'node_id']);
            $table->index('node_id');
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('node_workload_selected_nodes');
    }
};
