<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Node\RenameNodeWorkloadDnsName;
use App\Actions\Node\UpdateNodeWorkloadDomains;
use App\Actions\Node\UpdateNodeWorkloadProxyOptions;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\Sections\Concerns\AnswersWithMessage;
use App\Models\NodeWorkload;
use App\Support\ClusterDomainDns;
use App\Support\ClusterDomains;
use App\Support\ClusterGeneral;
use App\Support\ClusterProxyOptions;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\ValidationException;

/**
 * The Domains page of a cluster application or stack service (cluster-application/partials/domains.blade.php with Livewire
 * Project\ClusterApplication\DomainDns and ProxyOptions): components/resource/sections/ClusterDomains.svelte.
 */
class ClusterDomainsSection extends Controller implements ResourceSection, SectionRoutes
{
    use AnswersWithMessage;

    public static function routeNames(): array
    {
        return ['project.cluster-application.domains'];
    }

    public static function component(): string
    {
        return 'ClusterDomains';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var NodeWorkload $resource */
        abort_if($resource->isDatabase(), 404);
        $canUpdate = Gate::allows('update', $resource);
        $ingress = ClusterDomains::ingress($resource);
        $dns = ClusterDomainDns::data($resource);
        $dnsPending = in_array('Pending', array_column($dns['rows'], 'status'), true);
        $parameters = $request->route()->parameters();
        $url = fn (string $action): string => route("project.cluster-application.domains.{$action}", $parameters, absolute: false);

        return [
            'pollInterval' => match (true) {
                $dnsPending => 5000,
                ClusterDomains::certificatePending($resource, $ingress['ingressTls'], $ingress['domainCertificates']) => 10000,
                default => null,
            },
            'canUpdate' => $canUpdate,
            'routes' => array_map(fn (array $route): array => self::domain($resource, $route, $ingress), $resource->domain_routes ?? []),
            'wwwRedirect' => $resource->www_redirect,
            'forceHttps' => $resource->force_https,
            'permanentRedirect' => $resource->permanent_redirect,
            'suggestedDomain' => $canUpdate ? $ingress['suggestedDomain'] : null,
            'internalDns' => self::internalDns($resource),
            'ingress' => [
                'addresses' => $ingress['ingressAddresses'],
                'nodesUrl' => $ingress['ingressCluster'] === null ? null : route('node-cluster.nodes', ['cluster_uuid' => $ingress['ingressCluster']->uuid], absolute: false),
                'tls' => $ingress['ingressTls'],
                'routesV2' => $ingress['ingressRoutesV2'],
            ],
            // The www redirect hosts need DNS records too.
            'dnsHosts' => $resource->dnsHostnames(),
            'dnsRecords' => [
                'addresses' => array_map(fn (string $address): array => ['type' => dnsRecordTypeForIp($address), 'address' => $address], $dns['addresses']),
                'rows' => array_map(fn (array $row): array => [
                    ...$row,
                    'dns' => [
                        'hostname' => $row['hostname'],
                        'status' => $row['dns']['status']->value,
                        'label' => $row['dns']['status']->label($row['dns']['provider']),
                        'badgeType' => $row['dns']['status']->badgeType(),
                        'provider' => $row['dns']['provider'],
                    ],
                ], $dns['rows']),
            ],
            'options' => $resource->hasIngressRoutes() ? [
                'form' => ClusterProxyOptions::form($resource, $request->user()),
                'supported' => ClusterProxyOptions::supported($resource),
            ] : null,
            'urls' => [
                'add' => $url('add'),
                'update' => $url('update'),
                'remove' => $url('remove'),
                'generate' => $url('generate'),
                'redirects' => $url('redirects'),
                'internalDns' => $url('internal-dns-name'),
                'dnsRecords' => $url('dns-records'),
                'options' => $url('options'),
                'password' => $url('options.password'),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        Route::prefix('/domains')->name("project.{$type}.domains.")->controller(self::class)->group(function () {
            Route::post('/add', 'add')->name('add');
            Route::post('/update', 'update')->name('update');
            Route::post('/remove', 'remove')->name('remove');
            Route::post('/generate', 'generate')->name('generate');
            Route::post('/redirects', 'saveRedirects')->name('redirects');
            Route::post('/internal-dns-name', 'saveInternalDnsName')->name('internal-dns-name');
            Route::post('/dns-records', 'createDnsRecords')->name('dns-records');
            Route::post('/options', 'saveOptions')->name('options');
            Route::post('/options/password', 'generatePassword')->name('options.password');
        });
    }

    /** Show::addDomain(). */
    public function add(Request $request): JsonResponse
    {
        $workload = $this->workload($request);

        return $this->answerDomains('host', ClusterDomains::ADDED, fn () => ClusterDomains::add($workload, $this->parts($request), $request->user()));
    }

    /** Show::updateDomain(). */
    public function update(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $input = $request->validate(['routeHost' => 'required|string', 'routePath' => 'nullable|string', 'noindex' => 'required|boolean', 'wwwRedirect' => 'required|string']);

        return $this->answerDomains('host', ClusterDomains::SAVED, fn () => ClusterDomains::update(
            $workload,
            $input['routeHost'],
            $input['routePath'] ?? '',
            $this->parts($request),
            $request->boolean('noindex'),
            $input['wwwRedirect'],
            $request->user(),
        ));
    }

    /** Show::removeDomain(). */
    public function remove(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $input = $request->validate(['routeHost' => 'required|string', 'routePath' => 'nullable|string']);

        return $this->answerDomains('host', ClusterDomains::REMOVED, fn () => ClusterDomains::remove($workload, $input['routeHost'], $input['routePath'] ?? '', $request->user()));
    }

    /** Show::generateDomain(). */
    public function generate(Request $request): JsonResponse
    {
        $generated = ClusterDomains::generated($this->workload($request));
        if ($generated === null) {
            throw ValidationException::withMessages(['host' => ClusterDomains::NO_INGRESS]);
        }

        return SectionResponse::toasts([], ['domain' => $generated]);
    }

    /** Show::updateForceHttps() and updatePermanentRedirect(). */
    public function saveRedirects(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $input = $request->validate(['forceHttps' => 'required_without:permanentRedirect|boolean', 'permanentRedirect' => 'required_without:forceHttps|boolean']);
        $field = array_key_exists('forceHttps', $input) ? 'forceHttps' : 'permanentRedirect';
        $column = $field === 'forceHttps' ? 'force_https' : 'permanent_redirect';

        return $this->answerDomains($field, ClusterDomains::REDIRECT_SAVED, fn () => ClusterDomains::saveRedirects($workload, [$column => $request->boolean($field)], $request->user()));
    }

    /** Show::saveInternalDnsName(). */
    public function saveInternalDnsName(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $name = $this->typedText($request, 'internalDnsName');

        return $this->answer(fn (): string => ClusterGeneral::saveInternalDnsName($workload, $name, $request->user()));
    }

    /** DomainDns::createRecords(). */
    public function createDnsRecords(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $input = $request->validate(['hostname' => 'required|string', 'zoneId' => 'required|integer']);
        ['type' => $type, 'message' => $message] = ClusterDomainDns::createRecords($workload, $input['hostname'], (int) $input['zoneId']);

        return $type === 'success' ? SectionResponse::success(e($message)) : SectionResponse::error(e($message));
    }

    /** ProxyOptions::save(). */
    public function saveOptions(Request $request): JsonResponse
    {
        $workload = $this->workload($request);
        $request->validate(['basicAuthEnabled' => 'required|boolean', 'gzipEnabled' => 'required|boolean', 'stripPrefixEnabled' => 'required|boolean']);
        $texts = [];
        foreach (['basicAuthUsername', 'basicAuthPassword', 'allowedIps', 'requestHeaders', 'responseHeaders'] as $field) {
            $texts[$field] = $this->typedText($request, $field);
        }
        $workload = ClusterProxyOptions::save($workload, [
            ...$texts,
            'basicAuthEnabled' => $request->boolean('basicAuthEnabled'),
            'gzipEnabled' => $request->boolean('gzipEnabled'),
            'stripPrefixEnabled' => $request->boolean('stripPrefixEnabled'),
        ], $request->user());

        return SectionResponse::toasts([['success', 'Success', ClusterProxyOptions::SAVED]], ['saved' => true, 'values' => ClusterProxyOptions::form($workload, $request->user())]);
    }

    /** ProxyOptions::generatePassword(). */
    public function generatePassword(Request $request): JsonResponse
    {
        $this->workload($request);

        return SectionResponse::toasts([], ['password' => UpdateNodeWorkloadProxyOptions::generatePassword()]);
    }

    /**
     * Show::persistDomains(): the first validation message goes to one field.
     *
     * @param  callable(): NodeWorkload  $save
     */
    private function answerDomains(string $field, string $message, callable $save): JsonResponse
    {
        try {
            $save();
        } catch (ValidationException $exception) {
            throw ValidationException::withMessages([$field => collect($exception->errors())->flatten()->first()]);
        }

        return SectionResponse::success($message);
    }

    /** @return array{scheme: string, host: string, port: string, path: string} */
    private function parts(Request $request): array
    {
        $input = $request->validate(['scheme' => 'nullable|string', 'host' => 'nullable|string', 'port' => 'nullable', 'path' => 'nullable|string']);
        $port = $input['port'] ?? '';

        return [
            'scheme' => $input['scheme'] ?? '',
            'host' => $input['host'] ?? '',
            'port' => is_scalar($port) ? (string) $port : '',
            'path' => $input['path'] ?? '',
        ];
    }

    /**
     * @param  array<string, mixed>  $route
     * @param  array{ingressTls: bool, domainCertificates: array<string, array<string, mixed>>}  $ingress
     * @return array<string, mixed>
     */
    private static function domain(NodeWorkload $workload, array $route, array $ingress): array
    {
        $isHttps = $route['scheme'] === 'https';
        $certificate = $ingress['domainCertificates'][$route['host']] ?? null;

        return [
            'scheme' => $route['scheme'],
            'host' => $route['host'],
            'port' => (string) $route['port'],
            'path' => $route['path'],
            'noindex' => (bool) ($route['noindex'] ?? false),
            'displayUrl' => UpdateNodeWorkloadDomains::url($route),
            // The link opens the scheme that the ingress serves now.
            'openUrl' => ($isHttps && NodeWorkload::servesHttps($certificate) ? 'https' : 'http').'://'.$route['host'].$route['path'],
            'redirectsToHttps' => $isHttps && $workload->force_https,
            'badge' => $isHttps && $ingress['ingressTls'] ? ClusterDomains::httpsBadge($certificate) : null,
        ];
    }

    /** @return ?array{kind: string, name: string, suffix: string, stackAddress: ?string} */
    private static function internalDns(NodeWorkload $workload): ?array
    {
        return blank($workload->internal_dns_name) ? null : [
            'kind' => $workload->kindLabel(),
            'name' => $workload->internal_dns_name,
            'suffix' => RenameNodeWorkloadDnsName::SUFFIX,
            'stackAddress' => $workload->stack !== null && filled($workload->stack_service)
                ? strtolower((string) $workload->stack_service).'.'.$workload->stack->searchDomain()
                : null,
        ];
    }

    private function workload(Request $request): NodeWorkload
    {
        $workload = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $workload);
        abort_if($workload->isDatabase(), 404);

        return $workload;
    }
}
