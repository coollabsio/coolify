<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('cluster_moves', function (Blueprint $table) {
            $table->foreignId('node_stack_id')->nullable()->after('node_workload_id')->constrained('node_stacks')->nullOnDelete();
            $table->text('v4_domains')->nullable()->after('v4_fqdn');
        });
    }

    public function down(): void
    {
        Schema::table('cluster_moves', function (Blueprint $table) {
            $table->dropConstrainedForeignId('node_stack_id');
            $table->dropColumn('v4_domains');
        });
    }
};
