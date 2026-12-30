<?php

namespace Tests;

use Illuminate\Contracts\Console\Kernel;
use Illuminate\Foundation\Application;

trait CreatesApplication
{
    /**
     * Creates the application.
     */
    public function createApplication(): Application
    {
        // Container environment variables must never select the development database. PHPUnit does not change $_SERVER,
        // which Laravel reads first. PostgreSQL is only for phpunit.pgsql.xml, which forces its own database.
        $postgres = getenv('DB_CONNECTION') === 'pgsql' && getenv('DB_DATABASE') === 'coolify_testing';
        $variables = $postgres
            ? ['DB_CONNECTION' => 'pgsql', 'DB_DATABASE' => 'coolify_testing', 'DATABASE_URL' => '']
            : ['DB_CONNECTION' => 'testing'];
        foreach ($variables as $name => $value) {
            putenv("$name=$value");
            $_ENV[$name] = $_SERVER[$name] = $value;
        }

        $app = require __DIR__.'/../bootstrap/app.php';

        if ($app->configurationIsCached()) {
            throw new \RuntimeException('Clear the configuration cache before running tests.');
        }

        $app->make(Kernel::class)->bootstrap();

        $connection = $app->make('config')->get('database.default');
        $database = $app->make('config')->get("database.connections.$connection.database");
        if ([$connection, $database] !== ($postgres ? ['pgsql', 'coolify_testing'] : ['testing', ':memory:'])) {
            throw new \RuntimeException('Tests require their own database. Clear the configuration cache before running tests.');
        }

        return $app;
    }
}
