<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::table('integration_tokens', function (Blueprint $table) {
            // Deleting the last grant must never make a token unrestricted.
            $table->boolean('restrict_to_environments')->default(false);
        });
        Schema::create('environment_integration_token', function (Blueprint $table) {
            $table->foreignId('environment_id')->constrained()->cascadeOnDelete();
            $table->foreignId('integration_token_id')->constrained()->cascadeOnDelete();
            $table->primary(['integration_token_id', 'environment_id']);
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('environment_integration_token');
        Schema::table('integration_tokens', fn (Blueprint $table) => $table->dropColumn('restrict_to_environments'));
    }
};
