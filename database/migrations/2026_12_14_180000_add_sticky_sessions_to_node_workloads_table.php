<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->boolean('is_sticky_session_enabled')->default(false);
            $table->string('sticky_session_cookie_name')->nullable();
            $table->unsignedInteger('sticky_session_max_age')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn(['is_sticky_session_enabled', 'sticky_session_cookie_name', 'sticky_session_max_age']);
        });
    }
};
