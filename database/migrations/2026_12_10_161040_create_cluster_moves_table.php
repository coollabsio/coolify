<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * The moves of v4 resources to a cluster (decision 0041). A row keeps the v4 resource for the
     * Move back action until Coolify deletes it, 7 days after the move.
     */
    public function up(): void
    {
        Schema::create('cluster_moves', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->string('source_type');
            $table->unsignedBigInteger('source_id');
            $table->string('source_uuid');
            $table->string('source_name');
            $table->foreignId('node_workload_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('node_cluster_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('requested_by_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('status');
            $table->string('step')->nullable();
            $table->text('error')->nullable();
            $table->text('v4_fqdn')->nullable();
            $table->json('lost_settings')->nullable();
            $table->json('paused_v4_settings')->nullable();
            $table->text('log')->nullable();
            $table->timestamp('completed_at')->nullable();
            $table->timestamp('purge_after')->nullable();
            $table->timestamps();

            $table->index(['source_type', 'source_id']);
            $table->index(['status', 'purge_after']);
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('cluster_moves');
    }
};
