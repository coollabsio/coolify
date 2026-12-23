<?php

use App\Jobs\PullChangelog;
use App\Jobs\PullTemplatesFromCDN;
use Illuminate\Cache\ArrayStore;
use Illuminate\Cache\Repository as CacheRepository;
use Illuminate\Config\Repository;
use Illuminate\Foundation\Application;
use Illuminate\Http\Client\Factory;
use Illuminate\Support\Carbon;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Facade;
use Illuminate\Support\Facades\File;
use Illuminate\Support\Facades\Http;

require dirname(__DIR__, 4).'/vendor/autoload.php';

// No application boot, production environment, filesystem writes or network.
$fixture = json_decode(stream_get_contents(STDIN), true, flags: JSON_THROW_ON_ERROR);
$app = new Application(dirname(__DIR__));
Facade::setFacadeApplication($app);
$app->instance('config', new Repository([
    'app.env' => 'testing',
    'constants.coolify.version' => $fixture['version'],
    'constants.coolify.releases_url' => 'https://fixture.test/releases.json',
    'constants.services.official' => 'https://fixture.test/templates.json',
    'constants.services.file_name' => 'templates.json',
]));
Carbon::setTestNow($fixture['now']);
Cache::swap(new CacheRepository(new ArrayStore));
File::swap(new class
{
    public array $writes = [];

    public function exists(string $path): bool
    {
        return true;
    }

    public function put(string $path, string $content): int
    {
        $this->writes[basename($path)] = json_decode($content, true, flags: JSON_THROW_ON_ERROR);

        return strlen($content);
    }
});
Http::swap(new Factory);
Http::preventStrayRequests();
Http::fake([
    'https://fixture.test/releases.json' => Http::response($fixture['changelog']),
    'https://fixture.test/templates.json' => Http::response($fixture['templates']),
]);
(new PullChangelog)->handle();
(new PullTemplatesFromCDN)->handle();

$bundle = Cache::get(service_templates_cache_key());
echo json_encode([
    'files' => File::getFacadeRoot()->writes,
    'shared' => json_decode($bundle['json'], true, flags: JSON_THROW_ON_ERROR),
    'fetched_at' => $bundle['fetched_at'],
], JSON_THROW_ON_ERROR);
