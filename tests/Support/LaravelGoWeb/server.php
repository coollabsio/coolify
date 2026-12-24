<?php

/**
 * Router of the PHP comparison server (php -S). It runs the real HTTP kernel in the production environment, with public and
 * storage directories of the test, so that it writes no file into the worktree.
 */
use App\Rules\SafeWebhookUrl;
use Illuminate\Contracts\Http\Kernel;
use Illuminate\Http\Request;
use Tests\Support\LaravelGoStubs\OutsideWorld;

define('LARAVEL_START', microtime(true));
require __DIR__.'/../../../vendor/autoload.php';
$app = require __DIR__.'/../../../bootstrap/app.php';
$app->usePublicPath(getenv('LARAVEL_GO_WEB_DIR').'/public');
$app->useStoragePath(getenv('LARAVEL_GO_WEB_DIR').'/storage');
$kernel = $app->make(Kernel::class);
$kernel->bootstrap();
// Servers and providers are stubs. The names resolve as in tests/TestCase.php.
OutsideWorld::attach(getenv('LARAVEL_GO_WEB_WORLD'), getenv('LARAVEL_GO_WEB_WORLD_URL'))->usePhp();
SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => match (true) {
    $host === 'localhost' => ['127.0.0.1', '::1'],
    preg_match('/\.(invalid|test|example)$/', $host) === 1 => [],
    default => ['93.184.216.34'],
});
$response = $kernel->handle($request = Request::capture())->send();
$kernel->terminate($request, $response);
