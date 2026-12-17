<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('cluster_moves', function (Blueprint $table) {
            $table->timestamp('forward_started_at')->nullable()->after('purge_after');
            $table->timestamp('forward_ended_at')->nullable()->after('forward_started_at');
        });
    }

    public function down(): void
    {
        Schema::table('cluster_moves', function (Blueprint $table) {
            $table->dropColumn(['forward_started_at', 'forward_ended_at']);
        });
    }
};
