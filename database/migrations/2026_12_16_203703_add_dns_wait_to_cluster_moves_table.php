<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('cluster_moves', function (Blueprint $table) {
            $table->timestamp('certificates_expire_at')->nullable()->after('forward_ended_at');
            $table->timestamp('delete_postponed_at')->nullable()->after('certificates_expire_at');
            $table->timestamp('delete_warned_at')->nullable()->after('delete_postponed_at');
            $table->timestamp('certificate_warned_at')->nullable()->after('delete_warned_at');
        });
    }

    public function down(): void
    {
        Schema::table('cluster_moves', function (Blueprint $table) {
            $table->dropColumn(['certificates_expire_at', 'delete_postponed_at', 'delete_warned_at', 'certificate_warned_at']);
        });
    }
};
