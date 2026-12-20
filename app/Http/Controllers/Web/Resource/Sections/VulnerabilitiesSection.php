<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\ImageScan\ScanSettingsController;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Models\Application;
use App\Models\Server;
use App\Support\PostQuantum;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;

/**
 * The Vulnerabilities section of applications, databases, and services: the image-scan Livewire components
 * Vulnerabilities, Packages, and ScanSettings of the resource, as components/image-scan/{Vulnerabilities,Packages,
 * ScanSettings}.svelte (components/resource/sections/Vulnerabilities.svelte). Their data and mutations go to
 * Web\ImageScan\ResourceVulnerabilitiesController and ScanSettingsController, which authorize each request like the
 * Livewire components. Applications also show the Post quantum readiness (Livewire
 * Project\Application\PostQuantumReadiness, components/resource/PostQuantumReadiness.svelte).
 */
class VulnerabilitiesSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.vulnerabilities', 'project.database.vulnerabilities', 'project.service.vulnerabilities'];
    }

    public static function component(): string
    {
        return 'Vulnerabilities';
    }

    public static function props(Model $resource, Request $request): array
    {
        $type = str($request->route()->getName())->after('project.')->before('.')->value();

        return [
            'resourceType' => $type,
            'resourceUuid' => $resource->uuid,
            // <livewire:image-scan.scan-settings scope-type="{type}" :scope-uuid="$resource->uuid" />
            'scanSettings' => ScanSettingsController::props($type, $resource->uuid),
            'postQuantum' => $resource instanceof Application ? self::postQuantumProps($resource, $request) : null,
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/vulnerabilities/post-quantum', [self::class, 'checkPostQuantumDomains'])->name('project.application.vulnerabilities.post-quantum');
    }

    /**
     * PostQuantumReadiness::checkDomains() (wire:init): the TLS of each domain, with the badges of
     * components/post-quantum-algorithm.blade.php.
     */
    public function checkPostQuantumDomains(Request $request): JsonResponse
    {
        $application = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($application instanceof Application, 404);
        $this->authorize('view', $application);

        $domains = [];
        foreach (PostQuantum::checkApplicationDomains($application) as $domain => $hops) {
            $domains[] = [
                'domain' => (string) $domain,
                'hops' => $hops === null ? null : array_map(fn (array $hop): array => [
                    'from' => (string) $hop['from'],
                    'to' => (string) $hop['to'],
                    'error' => $hop['error'],
                    'keyExchange' => ['name' => $hop['key_exchange'], 'badge' => PostQuantum::badge($hop['key_exchange'])],
                    'certificate' => ['name' => $hop['certificate'], 'badge' => PostQuantum::badge($hop['certificate'], 'certificate')],
                    'ca' => $hop['ca'],
                    'tlsIssues' => array_values(array_filter([$hop['old_tls'] ? "{$hop['old_tls']} accepted" : null, $hop['rsa_key_exchange'] ? 'no forward secrecy' : null])),
                ], $hops),
            ];
        }

        return response()->json(['domains' => $domains]);
    }

    /**
     * post-quantum-readiness.blade.php without the domains (they load after the page).
     *
     * @return array<string, mixed>
     */
    private static function postQuantumProps(Application $application, Request $request): array
    {
        /** @var Server|null $server */
        $server = $application->destination?->server;
        $proxy = PostQuantum::proxyLabel($server);
        $proxySupport = $proxy ? $server->proxySupportsPostQuantumTls() : null;
        $proxyKeyExchange = match ($proxySupport) {
            true => 'X25519MLKEM768',
            false => 'X25519',
            null => null,
        };

        return [
            'proxy' => $proxy,
            'proxyKeyExchange' => ['name' => $proxyKeyExchange, 'badge' => PostQuantum::badge($proxyKeyExchange)],
            'proxyUpdateUrl' => $proxySupport === false ? route('server.proxy', ['server_uuid' => $server->uuid], absolute: false) : null,
            'browserBadges' => [
                'postQuantum' => ['name' => 'X25519MLKEM768', 'badge' => PostQuantum::badge('X25519MLKEM768')],
                'classical' => ['name' => 'X25519', 'badge' => PostQuantum::badge('X25519')],
            ],
            'checkUrl' => route('project.application.vulnerabilities.post-quantum', $request->route()->parameters(), absolute: false),
        ];
    }
}
