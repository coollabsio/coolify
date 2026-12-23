<?php

namespace App\Http\Controllers\Web\Resource\Sections\Domains;

use App\Actions\Domains\Dns\ApplyDnsRecordConfigurationFinished;
use App\Actions\Domains\Dns\CreateManagedDnsRecord;
use App\Actions\Domains\Dns\DomainConnect;
use App\Actions\Domains\Dns\DomainHostnames;
use App\Actions\Domains\Dns\LoadDnsProviderProposals;
use App\Actions\Domains\Dns\ReplaceManagedDnsRecord;
use App\Actions\Domains\DomainDnsTarget;
use App\Actions\Domains\DomainResult;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\User;
use App\Support\DnsRecordHints;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Route;

/**
 * The endpoints and answers that the application and service Domains sections share (DomainsSection,
 * ServiceDomainsSection): the DNS dialogs (connected DNS providers, Cloudflare Domain Connect) and the JSON answer
 * of a domain action for components/resource/sections/Domains*.svelte.
 *
 * Every endpoint authorizes `update` on the application or service; the actions authorize again. DNS provider
 * conflicts (the existing record that "Replace record" overwrites) stay on the server, per user and resource, like
 * the #[Locked] conflicts of the Livewire components.
 */
trait AnswersDomainActions
{
    /**
     * The domain state of the resource of the request, loaded from the database, after `update` was authorized.
     */
    abstract protected function domainTarget(Request $request): DomainDnsTarget;

    /**
     * @param  'application'|'service'  $type
     */
    protected static function dnsRoutes(string $type): void
    {
        Route::post('/domains/dns/proposals', [self::class, 'dnsProposals'])->name("project.{$type}.domains.dns.proposals");
        Route::post('/domains/dns/create', [self::class, 'dnsCreate'])->name("project.{$type}.domains.dns.create");
        Route::post('/domains/dns/replace', [self::class, 'dnsReplace'])->name("project.{$type}.domains.dns.replace");
        Route::post('/domains/dns/finished', [self::class, 'dnsFinished'])->name("project.{$type}.domains.dns.finished");
        Route::post('/domains/cloudflare/open', [self::class, 'cloudflareOpen'])->name("project.{$type}.domains.cloudflare.open");
        Route::post('/domains/cloudflare/apply', [self::class, 'cloudflareApply'])->name("project.{$type}.domains.cloudflare.apply");
    }

    /**
     * @param  'application'|'service'  $type
     * @param  array<string, string>  $parameters
     * @return array<string, string>
     */
    protected static function dnsUrls(string $type, array $parameters): array
    {
        $url = fn (string $name): string => route("project.{$type}.domains.{$name}", $parameters, absolute: false);

        return [
            'dnsProposals' => $url('dns.proposals'),
            'dnsCreate' => $url('dns.create'),
            'dnsReplace' => $url('dns.replace'),
            'dnsFinished' => $url('dns.finished'),
            'cloudflareOpen' => $url('cloudflare.open'),
            'cloudflareApply' => $url('cloudflare.apply'),
        ];
    }

    /**
     * The DNS values of the section props: the DNS entries dialog and the Cloudflare dialog.
     *
     * @return array<string, mixed>
     */
    protected static function dnsView(DomainDnsTarget $target): array
    {
        $hints = DomainHostnames::recordHints($target);

        return [
            'serverIp' => $target->serverIp(),
            'domainConnectAvailable' => DomainConnect::available(),
            'cloudflare' => ['hosts' => DomainHostnames::all($target), 'ip' => DomainConnect::publicIp($target) ?: 'Unavailable'],
            'dnsHints' => array_map(fn (array $record): array => [...$record, 'isPublic' => DnsRecordHints::isPublicAddress($record['value'])], $hints),
            'dnsCopyText' => DnsRecordHints::toCopyText($hints),
            'noPublicAddressMessage' => DnsRecordHints::NO_PUBLIC_ADDRESS_MESSAGE,
        ];
    }

    /**
     * Livewire openManualDnsRecords(): the DNS provider proposals for the DNS entries dialog.
     */
    public function dnsProposals(Request $request): JsonResponse
    {
        $target = $this->domainTarget($request);
        $result = new DomainResult;
        $result->dnsProviderProposals = LoadDnsProviderProposals::run($target);
        $result->event('open-dns-records-modal');

        return $this->answer($result, $target, $request);
    }

    /**
     * Livewire createManagedDnsRecord(): "Create DNS record" / "Add with ...".
     */
    public function dnsCreate(Request $request): JsonResponse
    {
        $data = $request->validate([
            'hostname' => ['required', 'string', 'max:253'],
            'zoneId' => ['required', 'integer'],
            'content' => ['nullable', 'string', 'max:64'],
        ]);
        $target = $this->domainTarget($request);
        $result = new DomainResult;
        CreateManagedDnsRecord::run($target, $data['hostname'], (int) $data['zoneId'], $data['content'] ?? null, $result);

        return $this->answer($result, $target, $request);
    }

    /**
     * Livewire replaceManagedDnsRecord(): "Replace record" of a conflict that the server stored.
     */
    public function dnsReplace(Request $request): JsonResponse
    {
        $data = $request->validate([
            'hostname' => ['required', 'string', 'max:253'],
            'zoneId' => ['required', 'integer'],
        ]);
        $target = $this->domainTarget($request);
        $conflict = $this->storedDnsConflicts($target, $request->user())[strtolower($data['hostname']).'|'.(int) $data['zoneId']] ?? null;
        $result = new DomainResult;
        ReplaceManagedDnsRecord::run($target, $data['hostname'], (int) $data['zoneId'], $conflict, $result);

        return $this->answer($result, $target, $request);
    }

    /**
     * Livewire dnsRecordConfigurationFinished(): the DnsRecordConfigurationFinished team event, passed on by the browser.
     */
    public function dnsFinished(Request $request): JsonResponse
    {
        $data = $request->validate(['event' => ['required', 'array']]);
        $target = $this->domainTarget($request);
        $result = new DomainResult;
        ApplyDnsRecordConfigurationFinished::run($target, $data['event'], $result);

        return $this->answer($result, $target, $request);
    }

    /**
     * Livewire openCloudflareAutoconfigureModal(): whether the Cloudflare dialog may open.
     */
    public function cloudflareOpen(Request $request): JsonResponse
    {
        $candidates = $this->domainCandidates($request);
        $target = $this->domainTarget($request);
        $result = new DomainResult;
        $open = DomainConnect::run($target, $result, $candidates);

        return $this->answer($result, $target, $request, ['cloudflareOpen' => $open, 'cloudflareHosts' => DomainHostnames::all($target, false, $candidates)]);
    }

    /**
     * Livewire applyCloudflareAutoconfigure(): the Domain Connect URLs that the browser opens.
     */
    public function cloudflareApply(Request $request): JsonResponse
    {
        $candidates = $this->domainCandidates($request);
        $target = $this->domainTarget($request);
        $result = new DomainResult;
        $open = DomainConnect::apply($target, $result, $candidates);

        return $this->answer($result, $target, $request, ['cloudflareOpen' => $open]);
    }

    /**
     * The answer of a domain action: toasts, browser events, field errors, the confirmation that the action needs,
     * and the DNS provider dialog. The client reloads the section props itself.
     *
     * @param  array<string, mixed>  $extra
     */
    protected function answer(DomainResult $result, DomainDnsTarget $target, Request $request, array $extra = []): JsonResponse
    {
        $conflicts = $this->storeDnsConflicts($target, $request->user(), $result);

        return SectionResponse::toasts($result->toasts(), [
            'events' => $result->events(),
            'errors' => $result->fieldErrors,
            'saved' => (bool) ($result->data['saved'] ?? false),
            'conflicts' => $result->conflicts,
            'dnsProvider' => [
                'open' => $result->showDnsProviderModal,
                'proposals' => $result->dnsProviderProposals === null ? null : array_map(fn (array $proposal): array => [
                    'hostname' => $proposal['hostname'],
                    'zoneId' => $proposal['zone_id'],
                    'zone' => $proposal['zone'],
                    'credential' => $proposal['credential'],
                    'target' => $proposal['target'],
                    'managed' => (bool) $proposal['managed'],
                ], $result->dnsProviderProposals),
                'conflicts' => array_map(fn (array $conflict): array => ['current' => $conflict['current'], 'proposed' => $conflict['proposed']], $conflicts),
            ],
            'openUrls' => $result->openUrls,
            ...$extra,
        ]);
    }

    /**
     * @return array<string, array{record_id: string, current: string, proposed: string}>
     */
    private function storedDnsConflicts(DomainDnsTarget $target, User $user): array
    {
        $conflicts = Cache::get($this->dnsConflictsKey($target, $user));

        return is_array($conflicts) ? $conflicts : [];
    }

    /**
     * @return array<string, array{record_id: string, current: string, proposed: string}>
     */
    private function storeDnsConflicts(DomainDnsTarget $target, User $user, DomainResult $result): array
    {
        $conflicts = $this->storedDnsConflicts($target, $user);
        if ($result->dnsConflicts === [] && $result->resolvedDnsConflicts === []) {
            return $conflicts;
        }

        $conflicts = [...$conflicts, ...$result->dnsConflicts];
        foreach ($result->resolvedDnsConflicts as $key) {
            unset($conflicts[$key]);
        }
        Cache::put($this->dnsConflictsKey($target, $user), $conflicts, now()->addHour());

        return $conflicts;
    }

    /**
     * The domains typed into the add or edit form (Livewire domainFormInputs()).
     *
     * @return array<int, string>
     */
    private function domainCandidates(Request $request): array
    {
        $data = $request->validate(['candidates' => ['nullable', 'array', 'max:2'], 'candidates.*' => ['nullable', 'string', 'max:2048']]);

        return array_values(array_filter($data['candidates'] ?? [], fn (mixed $candidate): bool => filled($candidate)));
    }

    private function dnsConflictsKey(DomainDnsTarget $target, User $user): string
    {
        $resource = $target->dnsResource();

        return "domains:dns-conflicts:{$user->id}:{$resource->getMorphClass()}:{$resource->getKey()}";
    }
}
