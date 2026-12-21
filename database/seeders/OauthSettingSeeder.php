<?php

namespace Database\Seeders;

use App\Models\OauthSetting;
use Illuminate\Database\Seeder;
use Illuminate\Support\Facades\DB;
use Illuminate\Support\Facades\Log;

class OauthSettingSeeder extends Seeder
{
    /**
     * Run the database seeds.
     */
    public function run(): void
    {
        try {
            $providers = collect([
                'azure',
                'bitbucket',
                'clerk',
                'discord',
                'github',
                'gitlab',
                'google',
                'oidc',
                'authentik',
                'infomaniak',
                'zitadel',
            ]);

            $isOauthSeeded = OauthSetting::count() > 0;

            // We changed how providers are defined in the database, so we authentik does not exists, we need to recreate all of the auth providers
            // Before authentik was a provider, providers started with 0 id

            $isOauthAuthentik = OauthSetting::where('provider', 'authentik')->exists();
            if (! $isOauthSeeded || $isOauthAuthentik) {
                foreach ($providers as $provider) {
                    OauthSetting::firstOrCreate(['provider' => $provider], $this->defaults($provider));
                }

                return;
            }

            DB::transaction(function () use ($providers) {
                $allProviders = OauthSetting::all();
                $notFoundProviders = $providers->diff($allProviders->pluck('provider'));

                $allProviders->each(function ($provider) {
                    $provider->delete();
                });
                $allProviders->each(function ($provider) {
                    $newProvider = $provider->replicate();
                    $newProvider->save();
                });

                foreach ($notFoundProviders as $provider) {
                    OauthSetting::create(['provider' => $provider, ...$this->defaults($provider)]);
                }
            });

        } catch (\Exception $e) {
            Log::error('OauthSettingSeeder failed: '.$e->getMessage());
        }
    }

    /**
     * Only the generic OIDC provider creates users while registration is disabled,
     * until the operator allows it for another provider.
     *
     * authentik sends email_verified=false by default since 2025.10, so its
     * sign-ups do not require a verified email unless the operator turns it on.
     *
     * @return array<string, mixed>
     */
    private function defaults(string $provider): array
    {
        return [
            'allow_registration' => $provider === 'oidc',
            ...($provider === 'authentik' ? ['require_email_verified' => false] : []),
        ];
    }
}
