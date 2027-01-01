<?php

use App\Livewire\Project\New\Select;
use Carbon\CarbonImmutable;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\File;

beforeEach(function () {
    Cache::flush();
});

it('returns the service templates bundle last updated timestamp', function () {
    $component = new Select;
    $templatePath = base_path('templates/'.config('constants.services.file_name'));

    $resources = $component->loadServices();

    expect($resources)
        ->toHaveKey('serviceTemplatesLastUpdated')
        ->and($resources['serviceTemplatesLastUpdated'])
        ->toBe(CarbonImmutable::createFromTimestamp(filemtime($templatePath))->timezone(config('app.timezone'))->format('M j, Y H:i'));
});

it('returns local, CDN, and default logo fallbacks for every service', function () {
    $services = (new Select)->loadServices()['services'];

    expect($services['opnform']['logo'])->toBe(versioned_logo_url('svgs/opnform.svg'))
        ->and($services['pydio-cells']['logo'])->toBe(versioned_logo_url('svgs/cells.svg'))
        ->and($services['pydio-cells']['logo_cdn_url'])
        ->toBe('https://raw.githubusercontent.com/coollabsio/coolify/refs/heads/main/public/svgs/cells.svg')
        ->and($services['pydio-cells']['logo_default_url'])->toBe(asset('svgs/default.webp'));
});

it('uses resource tile icons for databases', function () {
    $databases = collect((new Select)->loadServices()['databases'])->keyBy('id');

    foreach (['keydb', 'dragonfly', 'clickhouse'] as $database) {
        expect($databases[$database]['logo'])->toBe(resource_logo_url($database));
    }

    expect($databases['sqlite']['logoDark'])->toBe(resource_logo_url('sqlite-dark'))
        ->and($databases['clickhouse']['logoDark'])->toBe(resource_logo_url('clickhouse-dark'));
});

it('prefers embedded service template git timestamps from the templates bundle', function () {
    $path = base_path('templates/'.config('constants.services.file_name'));
    $payload = json_encode([
        'activepieces' => [
            'documentation' => 'https://coolify.io/docs',
            'slogan' => 'Open source no-code business automation.',
            'compose' => '',
            'tags' => null,
            'category' => 'automation',
            'logo' => 'images/default.webp',
            'minversion' => '0.0.0',
            'template_last_updated_at' => '2026-05-31T12:34:56+00:00',
        ],
    ]);

    File::partialMock()
        ->shouldReceive('exists')
        ->with($path)
        ->andReturn(true)
        ->shouldReceive('get')
        ->with($path)
        ->andReturn($payload);

    $resources = (new Select)->loadServices();

    expect($resources['services']['activepieces']['templateLastUpdated'])->toBe('May 31, 2026 12:34');
});

it('keeps service template keys for service selection and docs links', function () {
    $path = base_path('templates/'.config('constants.services.file_name'));
    File::partialMock()
        ->shouldReceive('exists')
        ->with($path)
        ->andReturn(true)
        ->shouldReceive('get')
        ->with($path)
        ->andReturn(json_encode([
            'denoKV' => [
                'documentation' => 'https://coolify.io/docs',
                'slogan' => 'Deno KV.',
                'compose' => '',
                'tags' => null,
                'category' => 'database',
                'logo' => 'images/default.webp',
                'minversion' => '0.0.0',
            ],
        ]));

    $services = collect((new Select)->loadServices()['services']);
    $denoKv = $services->firstWhere('id', 'denoKV');

    expect($denoKv)
        ->not->toBeNull()
        ->and($denoKv['docsSlug'])->toBe('denokv');
});

it('preserves one click service key casing when selecting a service template', function () {
    $component = new Select;
    $component->servers = collect();
    $component->allServers = collect();

    $component->setType('one-click-service-denoKV');

    expect($component->type)->toBe('one-click-service-denoKV');
});

it('links service websites to the project page instead of a shared host root', function () {
    $path = base_path('templates/'.config('constants.services.file_name'));
    $payload = json_encode([
        'uptime-kuma' => ['documentation' => 'https://github.com/louislam/uptime-kuma?tab=readme-ov-file&utm_source=coolify.io'],
        'alexandrie' => ['documentation' => 'https://www.github.com/Smaug6739/Alexandrie/tree/main/docs'],
        'radarr' => ['documentation' => 'https://hub.docker.com/r/linuxserver/radarr?utm_source=coolify.io'],
        'n8n' => ['documentation' => 'https://n8n.io/docs?utm_source=coolify.io'],
        'glances' => ['documentation' => 'https://nicolargo.github.io/glances/?utm_source=coolify.io'],
        'wireguard-easy' => ['documentation' => 'https://wg-easy.github.io/wg-easy/latest/?utm_source=coolify.io'],
        'diun' => ['documentation' => 'https://crazymax.dev/diun/install/docker/?utm_source=coolify.io'],
        'martin' => ['documentation' => 'https://maplibre.org/martin/installation/?utm_source=coolify.io'],
        'plex' => ['documentation' => 'https://docs.linuxserver.io/images/docker-plex/?utm_source=coolify.io'],
        'broken' => ['documentation' => 'not a url'],
    ]);

    File::partialMock()
        ->shouldReceive('exists')
        ->with($path)
        ->andReturn(true)
        ->shouldReceive('get')
        ->with($path)
        ->andReturn($payload);

    $services = (new Select)->loadServices()['services'];

    expect($services['uptime-kuma']['website'])->toBe('https://github.com/louislam/uptime-kuma?ref=coolify.io')
        ->and($services['alexandrie']['website'])->toBe('https://www.github.com/Smaug6739/Alexandrie?ref=coolify.io')
        ->and($services['radarr']['website'])->toBe('https://hub.docker.com/r/linuxserver/radarr?ref=coolify.io')
        ->and($services['n8n']['website'])->toBe('https://n8n.io?ref=coolify.io')
        ->and($services['glances']['website'])->toBe('https://nicolargo.github.io/glances?ref=coolify.io')
        ->and($services['wireguard-easy']['website'])->toBe('https://wg-easy.github.io/wg-easy/latest?ref=coolify.io')
        ->and($services['diun']['website'])->toBe('https://crazymax.dev/diun?ref=coolify.io')
        ->and($services['martin']['website'])->toBe('https://maplibre.org/martin?ref=coolify.io')
        ->and($services['plex']['website'])->toBe('https://docs.linuxserver.io/images/docker-plex?ref=coolify.io')
        ->and($services['broken']['website'])->toBeNull();
});
