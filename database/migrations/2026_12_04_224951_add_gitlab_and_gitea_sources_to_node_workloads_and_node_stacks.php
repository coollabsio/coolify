<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * A cluster application or Git stack reads a private repository through a GitLab or a Gitea
 * source of its team, like a GitHub App (decision 0011).
 */
return new class extends Migration
{
    public function up(): void
    {
        foreach (['node_workloads', 'node_stacks'] as $tableName) {
            Schema::table($tableName, function (Blueprint $table) {
                $table->foreignId('gitlab_app_id')->nullable()->constrained('gitlab_apps')->nullOnDelete();
                $table->foreignId('gitea_app_id')->nullable()->constrained('gitea_apps')->nullOnDelete();
            });
        }
    }

    public function down(): void
    {
        foreach (['node_workloads', 'node_stacks'] as $tableName) {
            Schema::table($tableName, function (Blueprint $table) {
                $table->dropConstrainedForeignId('gitea_app_id');
                $table->dropConstrainedForeignId('gitlab_app_id');
            });
        }
    }
};
