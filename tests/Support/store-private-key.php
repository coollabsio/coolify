<?php

use App\Models\PrivateKey;
use Illuminate\Contracts\Console\Kernel;

/**
 * Stores one private key again and again for some seconds, as a worker or web process does,
 * and prints the number of failed stores. Usage: php store-private-key.php <ssh-keys disk root> <seconds>
 */
[, $root, $seconds] = $argv;
require __DIR__.'/../../vendor/autoload.php';
$app = require __DIR__.'/../../bootstrap/app.php';
$app->make(Kernel::class)->bootstrap();
config(['filesystems.disks.ssh-keys.root' => $root]);

$key = new PrivateKey;
$key->setRawAttributes(['uuid' => 'concurrent-'.getmypid(), 'private_key' => encrypt('key')], true);
$failures = 0;
for ($end = microtime(true) + (float) $seconds; microtime(true) < $end;) {
    try {
        $key->storeInFileSystem();
    } catch (Throwable $e) {
        $failures++;
        fwrite(STDERR, $e->getMessage()."\n");
    }
}
echo $failures;
