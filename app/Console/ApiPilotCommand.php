<?php

namespace App\Console;

use Illuminate\Console\Command;
use Illuminate\Support\Facades\DB;
use Throwable;

abstract class ApiPilotCommand extends Command
{
    protected const MAX_INPUT = 1024;

    protected $hidden = true;

    public function handle(): int
    {
        $input = stream_get_contents($this->input->getStream() ?? STDIN, static::MAX_INPUT + 1);
        if ($input === false || strlen($input) > static::MAX_INPUT) {
            return self::INVALID;
        }

        $report = json_decode($input, true, 4);
        $method = $report['method'] ?? 'GET';
        $pattern = match ($method) {
            'GET' => '#\A/api/v1/(?:version|tags|servers/[A-Za-z0-9_-]{1,255}/resources|team|teams(?:/current)?|projects(?:/[A-Za-z0-9_-]{1,255}(?:/environments)?)?)\z#',
            'PATCH' => '#\A/api/v1/projects/[A-Za-z0-9_-]{1,255}\z#',
            default => null,
        };
        if (! $pattern || ! is_string($report['path'] ?? null) || ! preg_match($pattern, $report['path'])) {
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
