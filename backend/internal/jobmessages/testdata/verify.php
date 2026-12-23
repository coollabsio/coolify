<?php

// Use a disposable in-memory key. Return a boolean, never the signed URL.
use Illuminate\Contracts\Console\Kernel;
use Illuminate\Http\Request;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\URL;

require 'vendor/autoload.php';
$app = require 'bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();
[$key, $link] = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);
Carbon::setTestNow(Carbon::createFromTimestamp(1750000000));
$generator = clone URL::getFacadeRoot();
$generator->setKeyResolver(fn () => $key);
$generator->forceRootUrl('https://coolify.example.com');
$generator->forceScheme('https');
$php = $generator->temporarySignedRoute('verify.verify', Carbon::now()->addMinutes(60), [
    'id' => 0,
    'hash' => hash('sha256', 'owner@example.com'),
]);
$request = Request::create($link);
if (! hash_equals($php, $link) || ! $generator->hasValidSignature($request)) {
    exit(1);
}
Carbon::setTestNow(Carbon::now()->addMinutes(61));
exit($generator->hasValidSignature($request) ? 1 : 0);
