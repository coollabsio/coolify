<?php

use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\DB;

return new class extends Migration
{
    /**
     * Require verified email now applies to every OAuth provider. authentik sends
     * email_verified=false by default since 2025.10, so it starts with the setting
     * off to keep its sign-ups working. Operators can turn it on.
     */
    public function up(): void
    {
        DB::table('oauth_settings')->where('provider', 'authentik')->update(['require_email_verified' => false]);
    }

    public function down(): void
    {
        DB::table('oauth_settings')->where('provider', 'authentik')->update(['require_email_verified' => true]);
    }
};
