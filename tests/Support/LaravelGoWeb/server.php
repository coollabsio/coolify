<?php

/**
 * Router of the PHP comparison server (php -S). It runs the real HTTP kernel in the production environment, with public and
 * storage directories of the test, so that it writes no file into the worktree.
 */
use Illuminate\Contracts\Http\Kernel;
use Illuminate\Http\Request;

define('LARAVEL_START', microtime(true));
require __DIR__.'/../../../vendor/autoload.php';
$app = require __DIR__.'/../../../bootstrap/app.php';
$app->usePublicPath(getenv('LARAVEL_GO_WEB_DIR').'/public');
$app->useStoragePath(getenv('LARAVEL_GO_WEB_DIR').'/storage');
$kernel = $app->make(Kernel::class);
$response = $kernel->handle($request = Request::capture())->send();
$kernel->terminate($request, $response);
