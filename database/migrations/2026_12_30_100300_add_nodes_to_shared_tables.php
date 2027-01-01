<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('environment_variables', function (Blueprint $table) {
            $table->boolean('is_file_secret')->default(false);
            $table->integer('secret_file_uid')->nullable();
            $table->integer('secret_file_gid')->nullable();
            $table->string('secret_file_mode', 4)->nullable();
        });

        Schema::table('instance_settings', function (Blueprint $table) {
            $table->uuid('instance_uuid')->nullable()->unique();
            $table->boolean('is_nodes_enabled')->default(false);
            $table->string('flux_host')->nullable();
            $table->integer('flux_port')->nullable();
            $table->string('flux_signing_key_id')->nullable();
            $table->text('flux_signing_public_key')->nullable();
            $table->text('flux_signing_private_key')->nullable();
            $table->text('flux_internal_token')->nullable();
        });

        Schema::table('scheduled_database_backup_executions', function (Blueprint $table) {
            $table->string('sha256', 64)->nullable();
        });

        Schema::table('scheduled_tasks', function (Blueprint $table) {
            $table->foreignId('node_workload_id')->nullable()->constrained()->cascadeOnDelete();
        });

        Schema::table('scheduled_volume_backup_executions', function (Blueprint $table) {
            $table->string('sha256', 64)->nullable();
        });

        Schema::table('ssl_certificates', function (Blueprint $table) {
            $table->foreignId('node_cluster_id')->nullable()->constrained()->cascadeOnDelete();
            $table->unsignedBigInteger('server_id')->nullable()->change();
        });
        if (DB::getDriverName() === 'pgsql') {
            DB::statement('ALTER TABLE ssl_certificates ADD CONSTRAINT ssl_certificates_one_owner CHECK ((server_id IS NULL) <> (node_cluster_id IS NULL))');
        }
    }

    public function down(): void
    {
        DB::table('ssl_certificates')->whereNull('server_id')->delete();
        if (DB::getDriverName() === 'pgsql') {
            DB::statement('ALTER TABLE ssl_certificates DROP CONSTRAINT ssl_certificates_one_owner');
        }
        Schema::table('ssl_certificates', function (Blueprint $table) {
            $table->dropConstrainedForeignId('node_cluster_id');
            $table->unsignedBigInteger('server_id')->nullable(false)->change();
        });

        Schema::table('scheduled_volume_backup_executions', function (Blueprint $table) {
            $table->dropColumn('sha256');
        });

        Schema::table('scheduled_tasks', function (Blueprint $table) {
            $table->dropConstrainedForeignId('node_workload_id');
        });

        Schema::table('scheduled_database_backup_executions', function (Blueprint $table) {
            $table->dropColumn('sha256');
        });

        Schema::table('instance_settings', function (Blueprint $table) {
            $table->dropUnique(['instance_uuid']);
            $table->dropColumn(['instance_uuid', 'is_nodes_enabled', 'flux_host', 'flux_port', 'flux_signing_key_id', 'flux_signing_public_key', 'flux_signing_private_key', 'flux_internal_token']);
        });

        Schema::table('environment_variables', function (Blueprint $table) {
            $table->dropColumn(['is_file_secret', 'secret_file_uid', 'secret_file_gid', 'secret_file_mode']);
        });
    }
};
