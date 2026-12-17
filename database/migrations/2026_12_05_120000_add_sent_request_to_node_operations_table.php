<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * The exact request body of a `workload.deploy` command, encrypted: it has the environment and the
 * registry login. A replay sends the same bytes, because the command journal of Sentinel refuses a
 * command ID with another request.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('node_operations', function (Blueprint $table) {
            $table->longText('sent_request')->nullable();
        });
    }

    public function down(): void
    {
        Schema::table('node_operations', function (Blueprint $table) {
            $table->dropColumn('sent_request');
        });
    }
};
