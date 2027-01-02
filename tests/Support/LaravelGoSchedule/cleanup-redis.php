<?php

// Runs cleanup:redis in an image of Coolify, which has the extension phpredis. NOW is the time of the run.

use Carbon\CarbonImmutable;
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Artisan;

require __DIR__.'/../../../vendor/autoload.php';
$app = require __DIR__.'/../../../bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();
config(['app.maintenance.store' => 'array', 'cache.default' => 'array']);
Carbon::setTestNow(getenv('NOW'));
CarbonImmutable::setTestNow(getenv('NOW'));
exit(Artisan::call('cleanup:redis', ['--clear-locks' => true]));
