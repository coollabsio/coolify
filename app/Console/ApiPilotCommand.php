<?php

namespace App\Console;

use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Throwable;

abstract class ApiPilotCommand extends Command
{
    protected $hidden = true;

    public function handle(): int
    {
        $input = stream_get_contents($this->input->getStream() ?? STDIN, 1025);
        if ($input === false || strlen($input) > 1024) {
            return self::INVALID;
        }

        $report = json_decode($input, true, 3);
        if (! is_string($report['path'] ?? null) || ! preg_match('#\A/api/v1/(?:version|projects(?:/[A-Za-z0-9_-]{1,255})?)\z#', $report['path'])) {
            return self::INVALID;
        }

        try {
            // The parity runner uses a private schema. Never fall back to public.
            $schema = getenv('LARAVEL_GO_TEST_SCHEMA');
            if ($schema !== false && (! app()->environment('testing') || config('database.default') !== 'pgsql'
                || ! preg_match('/\Alaravel_go_[a-f0-9]{16}\z/', $schema)
                || DB::connection()->getDatabaseName() !== 'coolify_testing'
                || DB::scalar('SELECT current_schema()') !== $schema)) {
                return self::INVALID;
            }

            return $this->processReport($report);
        } catch (Throwable) {
            // Database errors can contain the token digest.
            return self::FAILURE;
        }
    }

    abstract protected function processReport(array $report): int;
}
