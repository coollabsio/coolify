<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::create('registry_credentials', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->string('name');
            $table->string('registry');
            $table->string('username');
            $table->text('password');
            $table->timestamps();

            $table->index(['team_id', 'registry']);
        });

        Schema::create('node_clusters', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->foreignId('created_by_user_id')->nullable()->constrained('users')->nullOnDelete();
            $table->string('name');
            $table->text('description')->nullable();
            $table->string('cidr');
            $table->string('wireguard_interface')->default('coolify0');
            $table->integer('wireguard_port')->default(51820);
            $table->unsignedBigInteger('desired_revision')->default(1);
            $table->string('network_status')->default('pending');
            $table->timestamp('last_reconciled_at')->nullable();
            $table->smallInteger('cpu_pressure_threshold')->default(95);
            $table->smallInteger('memory_pressure_threshold')->default(90);
            $table->smallInteger('disk_pressure_threshold')->default(90);
            $table->smallInteger('resource_stale_after_minutes')->default(5);
            $table->timestamp('network_unhealthy_notified_at')->nullable();
            $table->text('ingress_tls_key')->nullable();
            $table->unsignedBigInteger('ingress_tls_issuer_node_id')->nullable();
            $table->string('image_storage')->nullable();
            $table->string('image_repository')->nullable();
            $table->foreignId('image_registry_credential_id')->nullable()->constrained('registry_credentials')->nullOnDelete();
            $table->text('ingress_tls_previous_key')->nullable();
            $table->integer('failover_delay_seconds')->default(30);
            $table->boolean('is_failover_paused')->default(false);
            $table->timestamps();

            $table->unique(['team_id', 'cidr']);
            $table->unique(['team_id', 'name']);
        });

        Schema::create('nodes', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->foreignId('node_cluster_id')->nullable()->constrained()->nullOnDelete();
            $table->foreignId('private_key_id')->constrained()->restrictOnDelete();
            $table->string('name');
            $table->string('description')->nullable();
            $table->string('role')->default('worker')->index();
            $table->string('ip');
            $table->integer('port')->default(22);
            $table->string('user')->default('root');
            $table->string('wireguard_ip')->nullable();
            $table->string('workload_cidr')->nullable();
            $table->string('wireguard_public_key')->nullable();
            $table->string('wireguard_endpoint')->nullable();
            $table->unsignedBigInteger('network_applied_revision')->nullable();
            $table->json('network_observed_state')->nullable();
            $table->timestamp('wireguard_last_handshake_at')->nullable();
            $table->string('corrosion_status')->nullable();
            $table->string('corrosion_version')->nullable();
            $table->text('sentinel_token')->nullable();
            $table->string('sentinel_url')->nullable();
            $table->json('metadata')->nullable();
            $table->boolean('is_reachable')->default(false);
            $table->boolean('is_usable')->default(false);
            $table->text('validation_logs')->nullable();
            $table->json('sentinel_capabilities')->nullable();
            $table->string('sentinel_version', 100)->nullable();
            $table->timestamp('unreachable_since')->nullable();
            $table->timestamp('unreachable_notified_at')->nullable();
            $table->string('network_status')->nullable();
            $table->text('network_error')->nullable();
            $table->integer('network_attempts')->default(0);
            $table->timestamp('network_next_attempt_at')->nullable();
            $table->json('network_pending_leave')->nullable();
            $table->integer('flux_trust_bundle_version')->nullable();
            $table->timestampTz('flux_trust_bundle_acknowledged_at')->nullable();
            $table->string('flux_trust_bundle_error', 500)->nullable();
            $table->boolean('is_ingress')->default(false);
            $table->json('settings')->nullable();
            $table->json('volume_inventory')->nullable();
            $table->boolean('is_builder')->default(true);
            $table->string('image_cleanup_frequency')->default('0 0 * * *');
            $table->smallInteger('image_cleanup_threshold')->default(80);
            $table->unsignedBigInteger('workload_set_generation')->default(0);
            $table->string('workload_set_hash', 64)->nullable();
            $table->boolean('is_gpu_enabled')->default(false);
            $table->smallInteger('concurrent_builds')->default(1);
            // Null: Sentinel uses 50% of the memory of the Node, no CPU limit, and 20% of the root disk.
            $table->unsignedBigInteger('build_memory_limit_bytes')->nullable();
            $table->integer('build_cpu_limit_millis')->nullable();
            $table->unsignedBigInteger('build_cache_bytes')->nullable();
            $table->string('failover_state')->nullable();
            $table->timestamp('failover_started_at')->nullable();
            $table->timestamps();

            $table->unique(['node_cluster_id', 'wireguard_ip']);
            $table->unique(['node_cluster_id', 'workload_cidr']);
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('nodes');
        Schema::dropIfExists('node_clusters');
        Schema::dropIfExists('registry_credentials');
    }
};
