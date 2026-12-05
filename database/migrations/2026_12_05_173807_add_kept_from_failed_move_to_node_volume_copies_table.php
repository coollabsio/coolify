<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Target data of a failed move that a service already wrote to (decision 0007). A later move to
     * the same Node must not overwrite it.
     */
    public function up(): void
    {
        Schema::table('node_volume_copies', function (Blueprint $table) {
            $table->boolean('kept_from_failed_move')->default(false);
        });
    }

    public function down(): void
    {
        Schema::table('node_volume_copies', function (Blueprint $table) {
            $table->dropColumn('kept_from_failed_move');
        });
    }
};
