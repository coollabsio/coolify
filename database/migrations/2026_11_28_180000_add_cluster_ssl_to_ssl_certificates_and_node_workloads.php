<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Schema;

/**
 * SSL for cluster databases (decision 0034): a certificate belongs to a server (v4) or to a cluster
 * (the cluster CA and the database certificates of the cluster), and a cluster database gets the
 * v4 SSL settings and the SSL host names.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('ssl_certificates', function (Blueprint $table) {
            $table->foreignId('node_cluster_id')->nullable()->after('server_id')->constrained('node_clusters')->cascadeOnDelete();
            $table->unsignedBigInteger('server_id')->nullable()->change();
        });
        if (DB::getDriverName() === 'pgsql') {
            DB::statement('ALTER TABLE ssl_certificates ADD CONSTRAINT ssl_certificates_one_owner CHECK ((server_id IS NULL) <> (node_cluster_id IS NULL))');
        }
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->boolean('enable_ssl')->default(false);
            $table->string('ssl_mode')->nullable();
            $table->text('ssl_host_names')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn(['enable_ssl', 'ssl_mode', 'ssl_host_names']);
        });
        if (DB::getDriverName() === 'pgsql') {
            DB::statement('ALTER TABLE ssl_certificates DROP CONSTRAINT IF EXISTS ssl_certificates_one_owner');
        }
        Schema::table('ssl_certificates', function (Blueprint $table) {
            $table->dropConstrainedForeignId('node_cluster_id');
        });
    }
};
