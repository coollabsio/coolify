<?php

namespace Database\Seeders;

use App\Models\StandaloneDocker;
use App\Models\StandalonePostgresql;
use Illuminate\Database\Seeder;

class StandalonePostgresqlSeeder extends Seeder
{
    public function run(): void
    {
        StandalonePostgresql::create([
            'uuid' => 'postgresql',
            'name' => 'Local PostgreSQL',
            'description' => 'Local PostgreSQL for testing',
            // The model picks the mount path of the volume from the image, and does not see the default of the column.
            'image' => 'postgres:19-alpine',
            'postgres_password' => 'postgres',
            'environment_id' => 1,
            'destination_id' => 0,
            'destination_type' => StandaloneDocker::class,
        ]);
    }
}
