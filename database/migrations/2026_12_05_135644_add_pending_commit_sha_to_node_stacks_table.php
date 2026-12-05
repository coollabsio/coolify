<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The latest commit that a Git push sent while a deploy of the stack was queued or running. The
 * stack deploys it after that deploy ends. Null when no push waits.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_stacks', function (Blueprint $table) {
            $table->string('pending_commit_sha', 64)->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_stacks', function (Blueprint $table) {
            $table->dropColumn('pending_commit_sha');
        });
    }
};
