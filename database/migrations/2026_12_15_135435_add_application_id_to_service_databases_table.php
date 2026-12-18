<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

/**
 * A database container in the Compose file of an application gets a service_databases row too, so it can have
 * backup schedules. Such a row has application_id and no service_id.
 */
return new class extends Migration
{
    public function up(): void
    {
        Schema::table('service_databases', function (Blueprint $table) {
            $table->unsignedBigInteger('service_id')->nullable()->change();
            $table->unsignedBigInteger('application_id')->nullable()->index();
        });
    }

    public function down(): void
    {
        Schema::table('service_databases', function (Blueprint $table) {
            $table->dropIndex(['application_id']);
            $table->dropColumn('application_id');
        });
    }
};
