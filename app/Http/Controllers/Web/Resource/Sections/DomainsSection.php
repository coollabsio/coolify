<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Domains\Application\AddApplicationDomain;
use App\Actions\Domains\Application\CheckApplicationDomainDns;
use App\Actions\Domains\Application\GenerateApplicationDomain;
use App\Actions\Domains\Application\RegenerateApplicationDomainHost;
use App\Actions\Domains\Application\RemoveApplicationDomain;
use App\Actions\Domains\Application\SaveApplicationDomainSetting;
use App\Actions\Domains\Application\UpdateApplicationDomain;
use App\Actions\Domains\ApplicationDomains;
use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Actions\Domains\ServiceDomains;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\Sections\Domains\AnswersDomainActions;
use App\Http\Controllers\Web\Resource\Sections\Domains\IngressOptionsController;
use App\Models\Application;
use App\Support\DomainFavicon;
use App\Support\DomainUrlParts;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;

/**
 * The Domains section of applications (Livewire Project\Application\Domains): components/resource/sections/Domains.svelte.
 * The domain logic is in app/Actions/Domains (ApplicationDomains and Application/*), which the Livewire component
 * calls too. Each request loads the domains from the database; the browser keeps only the form state and sends the
 * confirmations (conflicts, unrecognized port) back as flags, like the Livewire properties forceSaveDomains and
 * forceUseUnknownPort.
 */
class DomainsSection extends Controller implements ResourceSection, SectionRoutes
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
        return ['project.application.domains'];
    }

    public static function component(): string
    {
        return 'Domains';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application $resource */
        $domains = ApplicationDomains::load(Application::query()->findOrFail($resource->getKey()));
        $parameters = $request->route()->parameters();
        $url = fn (string $name): string => route("project.application.domains.{$name}", $parameters, absolute: false);

        return [
            'view' => self::view($domains),
            // The Ingress options card, only with a configured domain (Livewire Project\Application\IngressOptions).
            'ingress' => collect($domains->domainRows)->contains(fn (array $row): bool => ! ($row['is_suggested'] ?? false))
                ? IngressOptionsController::props($domains->application, $request->user(), $parameters)
                : null,
            'labelsUrl' => route('project.application.configuration', $parameters, absolute: false).'#container-labels-section',
            'urls' => [
                'add' => $url('add'),
                'generate' => $url('generate'),
                'update' => $url('update'),
                'regenerate' => $url('regenerate'),
                'remove' => $url('remove'),
                'checkDns' => $url('check-dns'),
                'setting' => $url('setting'),
                ...self::dnsUrls('application', $parameters),
                'poll' => route('resource.domains.poll', ['type' => 'application', 'uuid' => $resource->uuid], absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/domains/add', [self::class, 'add'])->name('project.application.domains.add');
        Route::post('/domains/generate', [self::class, 'generate'])->name('project.application.domains.generate');
        Route::post('/domains/update', [self::class, 'update'])->name('project.application.domains.update');
        Route::post('/domains/regenerate', [self::class, 'regenerate'])->name('project.application.domains.regenerate');
        Route::post('/domains/remove', [self::class, 'remove'])->name('project.application.domains.remove');
        Route::post('/domains/check-dns', [self::class, 'checkDns'])->name('project.application.domains.check-dns');
        Route::post('/domains/setting', [self::class, 'setting'])->name('project.application.domains.setting');
        self::dnsRoutes('application');
        IngressOptionsController::routes();
    }

    /**
     * Livewire addDomain(), and confirmDomainUsage() / confirmUseUnknownPort() with `force` / `forcePort`.
     */
    public function add(Request $request): JsonResponse
    {
        $data = $request->validate([...self::PARTS_RULES, 'service' => ['nullable', 'string', 'max:255']]);
        $domains = $this->domains($request, $data);
        $result = new DomainResult;
        AddApplicationDomain::run($domains, '', $data['parts'] ?? [], (bool) ($data['partsChanged'] ?? false), $data['service'] ?? null, $result);

        return $this->answer($result, $domains, $request, ['portWarning' => $result->unrecognizedPort]);
    }

    /**
     * Livewire generateDomain().
     */
    public function generate(Request $request): JsonResponse
    {
        $data = $request->validate(['service' => ['nullable', 'string', 'max:255']]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        GenerateApplicationDomain::run($domains, null, $data['service'] ?? null, $result);

        return $this->answer($result, $domains, $request);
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
        ]);
        $domains = $this->domains($request, $data);
        $index = $domains->rowIndexByKey($data['domainKey']);
        $row = $index === null ? null : $domains->domainRows[$index];
        $result = new DomainResult;
        UpdateApplicationDomain::run($domains, $index, [
            'domain' => (string) ($row['url'] ?? ''),
            'parts' => $data['parts'] ?? [],
            'partsChanged' => (bool) ($data['partsChanged'] ?? false),
            'service' => $row['service'] ?? null,
            'indexing' => $data['indexing'],
            'redirect' => $data['redirect'],
            'originalRedirect' => $data['originalRedirect'],
            'wasRegenerated' => (bool) ($data['wasRegenerated'] ?? false),
            'generatedHost' => $data['generatedHost'] ?? null,
        ], $result);

        return $this->answer($result, $domains, $request, ['portWarning' => $result->unrecognizedPort]);
    }

    /**
     * Livewire regenerateEditingDomain(): a new host for the dialog; nothing is saved.
     */
    public function regenerate(Request $request): JsonResponse
    {
        $data = $request->validate(['domainKey' => ['required', 'string', 'max:64'], 'host' => ['nullable', 'string', 'max:2048']]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        RegenerateApplicationDomainHost::run($domains, $domains->rowIndexByKey($data['domainKey']), (string) ($data['host'] ?? ''), $result);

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
            RemoveApplicationDomain::run($domains, $index, $data['selectedActions'] ?? [], $result);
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
        CheckApplicationDomainDns::run($domains, $index, $result);

        return $this->answer($result, $domains, $request);
    }

    /**
     * Livewire updateForceHttps() / updatePermanentRedirect().
     */
    public function setting(Request $request): JsonResponse
    {
        $data = $request->validate([
            'setting' => ['required', Rule::in(['isForceHttpsEnabled', 'isPermanentRedirectEnabled'])],
            'enabled' => ['required', 'boolean'],
        ]);
        $domains = $this->domains($request);
        $result = new DomainResult;
        SaveApplicationDomainSetting::run($domains, $data['setting'], (bool) $data['enabled'], $result);

        return $this->answer($result, $domains, $request);
    }

    /**
     * Livewire pollDnsChecks() of the application and service Domains pages while a DNS check runs: the rows, and a
     * toast for each check of `checking` (row keys) that finished. Authorizes `view`, like Livewire. Not under the
     * project route: SwitchToResourceTeam must not switch the session team on a poll, and the poll keeps working
     * after a team switch in another tab, like a mounted Livewire component.
     */
    public function poll(Request $request, string $type, string $uuid): JsonResponse
    {
        $data = $request->validate(['checking' => ['nullable', 'array', 'max:500'], 'checking.*' => ['string', 'max:64']]);
        $resource = ConfigurationResource::fromUuid($type, $uuid, $request->user())->resource;
        $this->authorize('view', $resource);
        if ($type === 'service') {
            $domains = ServiceDomainsSection::load($resource);
            $rows = ServiceDomainsSection::rowsView($domains);
            $keys = array_map(ServiceDomains::rowKey(...), $domains->domainRows);
        } else {
            $domains = ApplicationDomains::load(Application::query()->findOrFail($resource->getKey()));
            $rows = self::view($domains)['rows'];
            $keys = array_map(ApplicationDomains::rowKey(...), $domains->domainRows);
        }

        $toasts = [];
        $checking = $data['checking'] ?? [];
        foreach ($rows as $position => $row) {
            if (in_array($keys[$position], $checking, true) && $row['dnsStatus'] !== 'checking') {
                [$toastType, $message] = DomainResult::dnsCheckNotification($row['url'], $row['dnsStatus']);
                $toasts[] = [$toastType, ['success' => 'Success', 'error' => 'Error'][$toastType] ?? 'Info', $message];
            }
        }

        return SectionResponse::toasts($toasts, ['rows' => $rows]);
    }

    protected function domainTarget(Request $request): DomainDnsTarget
    {
        return $this->domains($request);
    }

    /**
     * The domains of the application of the request, after `update` was authorized, with the confirmations of the
     * request (`force`: domain conflicts, `forcePort`: an unrecognized port).
     *
     * @param  array<string, mixed>  $data
     */
    private function domains(Request $request, array $data = []): ApplicationDomains
    {
        $application = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $application);
        $domains = ApplicationDomains::load(Application::query()->findOrFail($application->getKey()));
        $domains->forceSaveDomains = (bool) ($data['force'] ?? false);
        $domains->forceUseUnknownPort = (bool) ($data['forcePort'] ?? false);

        return $domains;
    }

    /**
     * The data that domains.blade.php, partials/domain-row.blade.php, and the DNS dialogs render.
     *
     * @return array<string, mixed>
     */
    private static function view(ApplicationDomains $domains): array
    {
        $application = $domains->application;

        return [
            'canUpdate' => Gate::allows('update', $application),
            'isCompose' => $domains->isCompose,
            'labelsAreWritable' => $domains->labelsAreWritable,
            'composeServices' => array_values($domains->composeServices),
            'isForceHttpsEnabled' => $application->isForceHttpsEnabled(),
            'isPermanentRedirectEnabled' => $application->isPermanentRedirectEnabled(),
            'rows' => collect($domains->domainRows)->map(function (array $row) use ($application, $domains): array {
                $publicUrl = getFqdnWithoutPort($row['url']);
                $editingParts = DomainUrlParts::split($row['url']);
                if ($row['has_port_override'] ?? false) {
                    $editingParts['port'] = (string) $row['internal_port'];
                }

                return [
                    'url' => $row['url'],
                    'service' => $row['service'] ?? null,
                    'publicUrl' => $publicUrl,
                    'faviconUrl' => $application->is_http_basic_auth_enabled ? null : DomainFavicon::url($publicUrl, $row['dns_status'] ?? null, $row['expected_ip'] ?? null),
                    'dnsStatus' => $row['dns_status'],
                    'dnsMessage' => $row['dns_message'] ?? '',
                    'internalPort' => $row['internal_port'] ?? null,
                    'hasPortOverride' => (bool) ($row['has_port_override'] ?? false),
                    'inheritedPort' => $row['inherited_port'] ?? null,
                    'isNoindexed' => $application->isDomainNoindexed($row['url']),
                    'domainKey' => ApplicationDomains::rowKey($row),
                    'editingParts' => $editingParts,
                    'direction' => $domains->isCompose ? $domains->serviceRedirectFor((string) $row['service']) : $domains->serviceRedirectFor(null),
                    'forceHttps' => $application->isForceHttpsEnabled(),
                ];
            })->values()->all(),
            ...self::dnsView($domains),
        ];
    }
}
