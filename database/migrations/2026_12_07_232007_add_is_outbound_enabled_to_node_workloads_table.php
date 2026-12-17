<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * Whether the containers of a cluster workload can open connections outside the cluster. Every
 * workload starts with outbound traffic on; the cluster firewall drops it when it is off.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->boolean('is_outbound_enabled')->default(true);
        });
    }

    public function down(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn('is_outbound_enabled');
        });
    }
};
