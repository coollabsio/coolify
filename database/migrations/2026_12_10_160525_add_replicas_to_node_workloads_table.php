<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The number of replicas of a cluster workload (decision 0042): one replica on each Node, so at
 * most the number of allowed Nodes. Every existing workload has one.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->unsignedSmallInteger('replicas')->default(1);
        });
    }

    public function down(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn('replicas');
        });
    }
};
