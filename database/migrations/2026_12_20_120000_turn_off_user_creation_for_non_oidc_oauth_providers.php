<?php

use App\Models\OauthSetting;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Database\Schema\Blueprint;
use Illuminate\Support\Facades\Schema;

return new class extends Migration
{
    /**
     * Every provider now has a user creation setting. Before, only OIDC used it,
     * and the column default turned it on for all providers. Turn it off for the
     * other providers, so they keep following the instance registration setting.
     */
    public function up(): void
    {
        Schema::table('oauth_settings', function (Blueprint $table) {
            $table->boolean('allow_registration')->default(false)->change();
        });

        OauthSetting::query()->where('provider', '!=', 'oidc')->update(['allow_registration' => false]);
    }

    public function down(): void
    {
        Schema::table('oauth_settings', function (Blueprint $table) {
            $table->boolean('allow_registration')->default(true)->change();
        });
    }
};
