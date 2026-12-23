<?php

namespace Tests\Support;

use Illuminate\Support\Str;

final class LaravelGoExtendedDatabase
{
    // The base fixture already creates a PostgreSQL database.
    public static function seedOtherEngines(array $location): void
    {
        foreach (STANDALONE_DATABASE_MODELS as $engine => $model) {
            if ($engine === 'postgresql') {
                continue;
            }
            $attributes = match ($engine) {
                'mongodb' => ['mongo_initdb_root_password' => Str::random(32)],
                'mariadb', 'mysql' => [$engine.'_root_password' => Str::random(32), $engine.'_password' => Str::random(32)],
                'clickhouse' => ['clickhouse_admin_password' => Str::random(32)],
                'influxdb' => ['influxdb_admin_password' => Str::random(32), 'influxdb_admin_token' => Str::random(32)],
                'sqlite' => ['image' => 'peakimages/sqlite:3.54.1-v0.2.0'],
                default => [$engine.'_password' => Str::random(32)],
            };
            $model::create($attributes + $location + ['name' => "db-$engine"]);
        }
    }
}
