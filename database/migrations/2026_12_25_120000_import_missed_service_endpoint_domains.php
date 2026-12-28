<?php

use App\Models\ServiceApplication;
use Illuminate\Database\Migrations\Migration;
use Illuminate\Support\Facades\Log;

return new class extends Migration
{
    /**
     * Imports the endpoint domains that 2026_11_26_160000 skips on an upgrade from 4.7. That import runs before
     * 2026_12_22_120000 adds `is_domain_removed`, which each save of a domain needs.
     * Applications that already have `domain_endpoints` stay unchanged, and endpoints without a domain get none.
     */
    public function up(): void
    {
        ServiceApplication::query()
            ->whereNull('domain_endpoints')
            ->with('service.server')
            ->chunkById(100, function ($applications): void {
                foreach ($applications as $application) {
                    try {
                        // Without a savepoint, a failed query stops the whole migration on PostgreSQL.
                        ServiceApplication::query()->withSavepointIfNeeded(
                            fn () => $application->importServiceEndpoints(generateMissing: false)
                        );
                    } catch (Throwable $e) {
                        Log::warning("Could not import the endpoint domains of service application {$application->uuid}: {$e->getMessage()}");
                    }
                }
            });
    }

    public function down(): void
    {
        // The variables keep the URLs, and the domains route the same endpoints.
    }
};
