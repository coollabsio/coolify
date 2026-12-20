<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    public function up(): void
    {
        Schema::create('trusted_publishers', function (Blueprint $table) {
            $table->id();
            $table->string('uuid')->unique();
            $table->foreignId('user_id')->constrained()->cascadeOnDelete();
            $table->foreignId('team_id')->constrained()->cascadeOnDelete();
            $table->string('name');
            $table->string('issuer');
            $table->string('audience');
            $table->string('subject');
            $table->json('claims')->nullable();
            $table->json('abilities');
            $table->json('scopes')->nullable();
            $table->unsignedSmallInteger('token_ttl_minutes')->default(15);
            $table->timestamp('last_used_at')->nullable();
            $table->timestamps();

            $table->index('issuer');
        });

        Schema::table('personal_access_tokens', function (Blueprint $table) {
            $table->foreignId('trusted_publisher_id')->nullable()->constrained()->cascadeOnDelete();
        });

        // One row for each exchanged ID token, so a token cannot be exchanged twice, also after a cache clear.
        Schema::create('trusted_publisher_redemptions', function (Blueprint $table) {
            $table->id();
            $table->string('token_hash', 64)->unique();
            $table->timestamp('expires_at')->index();
        });
    }

    public function down(): void
    {
        Schema::dropIfExists('trusted_publisher_redemptions');

        Schema::table('personal_access_tokens', function (Blueprint $table) {
            $table->dropConstrainedForeignId('trusted_publisher_id');
        });

        Schema::dropIfExists('trusted_publishers');
    }
};
