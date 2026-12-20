<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\Service\AddServiceDomain;
use App\Actions\Domains\Service\CheckServiceDomainDns;
use App\Actions\Domains\Service\GenerateServiceDomain;
use App\Actions\Domains\Service\RemoveServiceDomain;
use App\Actions\Domains\Service\SaveServiceDomainSetting;
use App\Actions\Domains\Service\UpdateServiceDomain;
use App\Actions\Domains\ServiceDomains;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\Sections\Domains\AnswersDomainActions;
use App\Models\Service;
use App\Models\ServiceApplication;
use App\Support\DomainFavicon;
use App\Support\DomainUrlParts;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;

/**
 * The Domains section of services (Livewire Project\Service\Domains): components/resource/sections/ServiceDomains.svelte.
 * The domain logic is in app/Actions/Domains (ServiceDomains and Service/*), which the Livewire component calls
 * too. Each request loads the domains from the database; the browser keeps only the form state and sends the
 * confirmations (conflicts, a port that the service does not require) back as flags, like the Livewire properties
 * forceSaveDomains and forceRemovePort.
 */
class ServiceDomainsSection extends Controller implements ResourceSection, SectionRoutes
{
    use AnswersDomainActions;

    private const PARTS_RULES = [
        'parts' => ['nullable', 'array'],
        'parts.scheme' => ['nullable', 'string', 'max:16'],
        'parts.host' => ['nullable', 'string', 'max:2048'],
        'parts.port' => ['nullable', 'string', 'max:16'],
        'parts.path' => ['nullable', 'string', 'max:2048'],
        'partsChanged' => ['boolean'],
        'force' => ['boolean'],
        'forcePort' => ['boolean'],
    ];

    public static function routeNames(): array
    {
        return ['project.service.domains'];
    }

    public static function component(): string
    {
        return 'ServiceDomains';
    }

    public static function props(Model $resource, Request $request): array
    {
        $domains = self::load($resource);
        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.service.domains.{$name}", $parameters, absolute: false);
        $service = $domains->service;

        return [
            'view' => [
                'canUpdate' => Gate::allows('update', $service),
                'serviceApps' => collect($domains->serviceApps)->map(fn (array $app): array => [
                    'id' => $app['id'],
                    'name' => $app['name'],
                    'label' => str($app['name'])->headline()->value(),
                    'image' => $app['image'],
                    'requiredPort' => $app['required_port'],
                    'endpoints' => $app['endpoints'] ?? [],
                    'forceHttps' => (bool) ($domains->forceHttpsRedirects[$app['id']] ?? true),
                    'permanentRedirect' => (bool) ($domains->permanentRedirects[$app['id']] ?? false),
                    'direction' => $domains->serviceRedirectFor($app['id']),
                ])->values()->all(),
                'rows' => self::rowsView($domains),
                ...self::dnsView($domains),
            ],
            'urls' => [
                'add' => $url('add'),
                'generate' => $url('generate'),
                'update' => $url('update'),
                'regenerate' => $url('regenerate'),
                'remove' => $url('remove'),
                'checkDns' => $url('check-dns'),
                'setting' => $url('setting'),
                ...self::dnsUrls('service', $parameters),
                'poll' => route('resource.domains.poll', ['type' => 'service', 'uuid' => $resource->uuid], absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'service') {
            return;
        }
        Route::post('/domains/add', [self::class, 'add'])->name('project.service.domains.add');
        Route::post('/domains/generate', [self::class, 'generate'])->name('project.service.domains.generate');
        Route::post('/domains/update', [self::class, 'update'])->name('project.service.domains.update');
        Route::post('/domains/regenerate', [self::class, 'regenerate'])->name('project.service.domains.regenerate');
        Route::post('/domains/remove', [self::class, 'remove'])->name('project.service.domains.remove');
        Route::post('/domains/check-dns', [self::class, 'checkDns'])->name('project.service.domains.check-dns');
        Route::post('/domains/setting', [self::class, 'setting'])->name('project.service.domains.setting');
        self::dnsRoutes('service');
    }

    /**
     * The domains of the service, freshly from the database.
     */
    public static function load(Model $service): ServiceDomains
    {
        return ServiceDomains::load(Service::query()->findOrFail($service->getKey()));
    }

    /**
     * The rows that partials/domain-table.blade.php renders.
     *
     * @return array<int, array<string, mixed>>
     */
    public static function rowsView(ServiceDomains $domains): array
    {
        $applications = $domains->service->applications;

        return collect($domains->domainRows)->map(function (array $row) use ($applications, $domains): array {
            /** @var ServiceApplication|null $application */
            $application = $applications->firstWhere('id', $row['service_application_id']);
            $publicUrl = getFqdnWithoutPort($row['url']);
            $editingParts = DomainUrlParts::split($row['url']);
            if (filled($row['internal_port'] ?? null)) {
                $editingParts['port'] = (string) $row['internal_port'];
            }

            return [
                'url' => $row['url'],
                'serviceApplicationId' => (int) $row['service_application_id'],
                'serviceName' => $row['service_name'] ?? null,
                'serviceLabel' => filled($row['service_name'] ?? null) ? str($row['service_name'])->headline()->value() : '-',
                'publicUrl' => $publicUrl,
                'faviconUrl' => $application?->hasProxyBasicAuth() ? null : DomainFavicon::url($publicUrl, $row['dns_status'] ?? null, $row['expected_ip'] ?? null),
                'dnsStatus' => $row['dns_status'],
                'dnsMessage' => $row['dns_message'] ?? '',
                'internalPort' => $row['internal_port'] ?? null,
                'hasPortOverride' => (bool) ($row['has_port_override'] ?? false),
                'endpointKey' => $row['endpoint_key'] ?? null,
                'endpointLabel' => $row['endpoint_label'] ?? null,
                'isNoindexed' => (bool) $application?->isDomainNoindexed($row['url']),
                'domainKey' => ServiceDomains::rowKey($row),
                'editingParts' => $editingParts,
                'direction' => $domains->serviceRedirectFor((int) $row['service_application_id']),
                'forceHttps' => (bool) ($domains->forceHttpsRedirects[$row['service_application_id']] ?? true),
            ];
        })->values()->all();
    }

    /**
     * Livewire addDomain() (with the selected `endpoint` of a Garage, MinIO, or Logto application), and confirmDomainUsage() / confirmRemovePort() with `force` / `forcePort`.
     */
    public function add(Request $request): JsonResponse
    {
        $data = $request->validate([...self::PARTS_RULES, 'serviceApplicationId' => ['nullable', 'integer'], 'endpoint' => ['nullable', 'string', 'max:64']]);
        $domains = $this->domains($request, $data);
        $result = new DomainResult;
        AddServiceDomain::run($domains, '', $data['parts'] ?? [], (bool) ($data['partsChanged'] ?? false), $data['serviceApplicationId'] ?? null, $result, $data['endpoint'] ?? null);

        return $this->answer($result, $domains, $request, ['portRequirement' => $result->portRequirement]);
    }

    /**
     * Livewire generateDomain(): a URL for the add form; nothing is saved.
     */
    public function generate(Request $request): JsonResponse
    {
        $data = $request->validate(['serviceApplicationId' => ['nullable', 'integer']]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        GenerateServiceDomain::run($domains, $data['serviceApplicationId'] ?? null, $result);

        $domain = $result->data['domain'] ?? null;

        return $this->answer($result, $domains, $request, ['domainParts' => $domain === null ? null : DomainUrlParts::split($domain)]);
    }

    /**
     * Livewire updateDomain() for the row of `domainKey`, and its confirmations with `force` / `forcePort`.
     */
    public function update(Request $request): JsonResponse
    {
        $data = $request->validate([
            ...self::PARTS_RULES,
            'domainKey' => ['required', 'string', 'max:64'],
            'indexing' => ['required', 'string', 'max:16'],
            'redirect' => ['required', 'string', 'max:16'],
            'originalRedirect' => ['required', 'string', 'max:16'],
            'wasRegenerated' => ['boolean'],
            'generatedHost' => ['nullable', 'string', 'max:255'],
            'endpoint' => ['nullable', 'string', 'max:64'],
        ]);
        $domains = $this->domains($request, $data);
        $index = $domains->rowIndexByKey($data['domainKey']);
        $row = $index === null ? null : $domains->domainRows[$index];
        $result = new DomainResult;
        UpdateServiceDomain::run($domains, $index, [
            'domain' => (string) ($row['url'] ?? ''),
            'parts' => $data['parts'] ?? [],
            'partsChanged' => (bool) ($data['partsChanged'] ?? false),
            'serviceApplicationId' => isset($row['service_application_id']) ? (int) $row['service_application_id'] : null,
            'indexing' => $data['indexing'],
            'redirect' => $data['redirect'],
            'originalRedirect' => $data['originalRedirect'],
            'wasRegenerated' => (bool) ($data['wasRegenerated'] ?? false),
            'generatedHost' => $data['generatedHost'] ?? null,
            'endpoint' => $data['endpoint'] ?? null,
        ], $result);

        return $this->answer($result, $domains, $request, ['portRequirement' => $result->portRequirement]);
    }

    /**
     * Livewire regenerateEditingDomain(): a new host for the dialog; nothing is saved.
     */
    public function regenerate(Request $request): JsonResponse
    {
        $data = $request->validate(['domainKey' => ['required', 'string', 'max:64'], 'host' => ['nullable', 'string', 'max:2048']]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        GenerateServiceDomain::host($domains, $domains->rowIndexByKey($data['domainKey']), (string) ($data['host'] ?? ''), $result);

        return $this->answer($result, $domains, $request, [
            'generatedHost' => $result->data['generatedHost'] ?? null,
            'host' => $result->data['host'] ?? null,
        ]);
    }

    /**
     * Livewire removeDomainByKey().
     */
    public function remove(Request $request): JsonResponse
    {
        $data = $request->validate([
            'domainKey' => ['required', 'string', 'max:64'],
            'selectedActions' => ['nullable', 'array'],
            'selectedActions.*' => ['string', 'max:64'],
        ]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        $index = $domains->rowIndexByKey($data['domainKey']);
        if ($index !== null) {
            RemoveServiceDomain::run($domains, $index, $data['selectedActions'] ?? [], $result);
        }

        return $this->answer($result, $domains, $request);
    }

    /**
     * Livewire checkDomainDns() for the row of `domainKey`, or checkAllDns() without it.
     */
    public function checkDns(Request $request): JsonResponse
    {
        $data = $request->validate(['domainKey' => ['nullable', 'string', 'max:64']]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        $index = filled($data['domainKey'] ?? null) ? ($domains->rowIndexByKey($data['domainKey']) ?? -1) : null;
        CheckServiceDomainDns::run($domains, $index, $result);

        return $this->answer($result, $domains, $request);
    }

    /**
     * Livewire updatedForceHttpsRedirects() / updatedPermanentRedirects() of one service application.
     */
    public function setting(Request $request): JsonResponse
    {
        $data = $request->validate([
            'setting' => ['required', Rule::in(['forceHttpsRedirects', 'permanentRedirects'])],
            'serviceApplicationId' => ['required', 'integer'],
            'enabled' => ['required', 'boolean'],
        ]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        SaveServiceDomainSetting::run($domains, $data['setting'], $this->serviceApplicationId($domains, $data['serviceApplicationId']), (bool) $data['enabled'], $result);

        return $this->answer($result, $domains, $request);
    }

    protected function domainTarget(Request $request): DomainDnsTarget
    {
        return $this->domains($request);
    }

    /**
     * The domains of the service of the request, after `update` was authorized, with the confirmations of the
     * request (`force`: domain conflicts, `forcePort`: a port that the service does not require).
     *
     * @param  array<string, mixed>  $data
     */
    private function domains(Request $request, array $data = []): ServiceDomains
    {
        $service = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $service);
        $domains = self::load($service);
        $domains->forceSaveDomains = (bool) ($data['force'] ?? false);
        $domains->forceRemovePort = (bool) ($data['forcePort'] ?? false);

        return $domains;
    }

    /**
     * A service application id of this service; 404 for any other id.
     */
    private function serviceApplicationId(ServiceDomains $domains, int $id): int
    {
        abort_unless($domains->findServiceApp($id) !== null, 404);

        return $id;
    }
}
