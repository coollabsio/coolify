{{-- The links of a cluster application, or of every service of a cluster stack (pass stack and its workloads).
     Pass domainCertificates when a list renders many rows, so each row does not query the clusters. --}}
@props(['workload' => null, 'stack' => null, 'workloads' => null, 'fullWidth' => false, 'compact' => false, 'domainCertificates' => null])

@php
    $linkItemClasses = 'listbox-option justify-start! gap-2.5!';
    $isStack = $stack !== null;
    /** @var list<array{badge: string, muted: bool, text: string, href?: string, external?: bool, service?: string}> $rows */
    $rows = [];
    $domainRows = function (\App\Models\NodeWorkload $workload, ?array $certificates, ?string $service) use (&$rows): void {
        $certificates ??= $workload->domainCertificates();
        foreach ($workload->domain_routes ?? [] as $route) {
            $servesHttps = $route['scheme'] === 'https' && \App\Models\NodeWorkload::servesHttps($certificates[$route['host']] ?? null);
            $url = ($servesHttps ? 'https://' : 'http://').$route['host'].$route['path'];
            $rows[] = ['badge' => 'External', 'muted' => false, 'text' => $url, 'href' => $url, 'external' => true, 'service' => $service];
        }
    };

    if ($isStack) {
        foreach ($workloads ?? $stack->workloads as $service) {
            $rows[] = ['badge' => 'Stack', 'muted' => false, 'text' => strtolower((string) $service->stack_service).'.'.$stack->searchDomain(), 'service' => $service->stack_service];
            $domainRows($service, null, $service->stack_service);
        }
    } else {
        $rows[] = $workload->internal_dns_name
            ? ['badge' => 'Internal mesh', 'muted' => false, 'text' => $workload->internal_dns_name.'.default.coolify.internal', 'href' => 'http://'.$workload->internal_dns_name.'.default.coolify.internal', 'external' => true]
            : ['badge' => 'Internal mesh', 'muted' => true, 'text' => 'Pending'];
        if ($workload->node_stack_id !== null && $workload->stack !== null) {
            $rows[] = ['badge' => 'Stack', 'muted' => false, 'text' => strtolower((string) $workload->stack_service).'.'.$workload->stack->searchDomain()];
            if ($workload->stack->link()) {
                $rows[] = ['badge' => 'Stack', 'muted' => true, 'text' => 'Open '.$workload->stack->name, 'href' => $workload->stack->link()];
            }
        }
        $domainRows($workload, $domainCertificates, null);
    }
    if (! collect($rows)->contains('badge', 'External')) {
        $rows[] = ['badge' => 'External', 'muted' => true, 'text' => 'Not available yet'];
    }
@endphp

<div @class([
    'relative' => ! $compact,
    'static' => $compact,
    'w-full' => $fullWidth,
]) x-data="{ open: false }"
    x-effect="$dispatch('resource-actions-toggled', { open })" @keydown.escape.window="open = false">
    <button type="button" @click="open = !open" @click.outside="open = false"
        title="{{ $isStack ? 'Open stack links' : 'Open cluster application links' }}"
        @class([
            'app-tab shrink-0 gap-1' => ! $fullWidth && ! $compact,
            'button w-full justify-between' => $fullWidth,
            'inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border border-neutral-200 bg-neutral-100 px-2 text-xs font-medium leading-none text-neutral-700 dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-white' => $compact,
        ])>
        <span class="inline-flex items-center gap-2">
            @unless ($compact)
                <x-reicon name="external-link" class="size-3.5 shrink-0 opacity-70" />
            @endunless
            Links
        </span>
        <span class="inline-flex transition-transform" :class="open && 'rotate-180'">
            <x-reicon name="chevron-down" class="size-3 opacity-55" />
        </span>
    </button>
    <div x-show="open" x-cloak x-transition.origin.top.right role="menu"
        @class([
            'listbox-panel top-full! mt-1!',
            'left-0! right-0! w-full! min-w-0! max-w-none!' => $fullWidth,
            'left-1/2! right-auto! w-[calc(100vw-2rem)]! max-w-md! min-w-0! -translate-x-1/2' => $compact,
            'right-0! left-auto! min-w-72! max-w-96!' => ! $fullWidth && ! $compact,
        ])>
        @foreach ($rows as $row)
            @php
                $badge = $row['muted']
                    ? 'bg-neutral-500/10 text-neutral-500 ring-neutral-500/20'
                    : 'bg-success/10 text-success ring-success/20';
            @endphp
            @if (isset($row['href']))
                <a class="{{ $linkItemClasses }}" href="{{ $row['href'] }}" role="menuitem"
                    @if ($row['external'] ?? false) target="_blank" rel="noopener noreferrer" @else {{ wireNavigate() }} @endif>
            @else
                <div class="{{ $linkItemClasses }} cursor-default!" @if ($row['muted']) aria-disabled="true" @endif>
            @endif
                <span class="shrink-0 rounded-md px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ring-1 {{ $badge }}">
                    {{ $row['badge'] }}
                </span>
                <span @class(['min-w-0 truncate', 'text-neutral-500 dark:text-fg-dim' => $row['muted'] && ! isset($row['href'])])>{{ $row['text'] }}</span>
                @if (filled($row['service'] ?? null))
                    <span class="ml-auto shrink-0 text-xs text-neutral-400 dark:text-fg-faint">{{ $row['service'] }}</span>
                @endif
            @if (isset($row['href']))
                </a>
            @else
                </div>
            @endif
        @endforeach
    </div>
</div>
