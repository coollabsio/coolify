<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        if (Schema::hasColumn('applications', 'custom_docker_build_options')) {
            return;
        }

        Schema::table('applications', function (Blueprint $table) {
            $table->text('custom_docker_build_options')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('applications', function (Blueprint $table) {
            $table->dropColumn('custom_docker_build_options');
        });
    }
};
