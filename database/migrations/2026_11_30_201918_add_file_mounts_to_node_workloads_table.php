<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * File mounts of a cluster application or database, and the v4 custom configuration and init
 * scripts of a cluster database. Sentinel writes them on the host with workload.files.v1. All three
 * are encrypted, like v4 LocalFileVolume content. A revision keeps the contents of its files in
 * file_contents, encrypted, and only a digest of each file in its plain configuration.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->text('file_mounts')->nullable();
            $table->text('database_config')->nullable();
            $table->text('database_init_scripts')->nullable();
        });
        Schema::table('node_workload_revisions', function (Blueprint $table) {
            $table->text('file_contents')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn(['file_mounts', 'database_config', 'database_init_scripts']);
        });
        Schema::table('node_workload_revisions', function (Blueprint $table) {
            $table->dropColumn('file_contents');
        });
    }
};
