<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The newest deploy of another revision that was requested while this operation was active on the
 * same workload and server. It starts when this operation ends (DeployPendingRevision).
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_operations', function (Blueprint $table) {
            $table->json('pending_deployment')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_operations', function (Blueprint $table) {
            $table->dropColumn('pending_deployment');
        });
    }
};
