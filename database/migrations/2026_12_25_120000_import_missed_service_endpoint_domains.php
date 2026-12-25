<?php

use Illuminate\Database\Migrations\Migration;

return new class extends Migration
{
    /**
     * Saving the domains of a service application needs `is_domain_removed`. An upgrade from a version without that
     * column runs the first import before the column exists, so it imports nothing. The import skips the
     * applications that have their endpoint domains.
     */
    public function up(): void
    {
        (require database_path('migrations/2026_11_26_160000_import_service_endpoint_domains.php'))->up();
    }

    public function down(): void
    {
        // The variables keep the URLs, and the domains route the same endpoints.
    }
};
