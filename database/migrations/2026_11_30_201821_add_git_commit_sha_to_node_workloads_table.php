<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The v4 commit SHA of the Git Source page: a full commit that manual and API builds of a cluster
 * application build instead of the head of its branch. Null builds the head, as before.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->string('git_commit_sha', 64)->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_workloads', function (Blueprint $table) {
            $table->dropColumn('git_commit_sha');
        });
    }
};
