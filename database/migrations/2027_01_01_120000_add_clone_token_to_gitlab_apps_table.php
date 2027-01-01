<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('gitlab_apps', function (Blueprint $table) {
            $table->longText('clone_access_token')->nullable();
            $table->longText('clone_refresh_token')->nullable();
            $table->integer('clone_expires_at')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('gitlab_apps', function (Blueprint $table) {
            $table->dropColumn(['clone_access_token', 'clone_refresh_token', 'clone_expires_at']);
        });
    }
};
