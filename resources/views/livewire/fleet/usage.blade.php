@php
    $checkbox = fn (bool $selected) => $selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    $groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
    $muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    $link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
    $dot = [
        'success' => 'bg-emerald-500',
        'warning' => 'bg-orange-500 dark:bg-warning',
        'error' => 'bg-red-500 dark:bg-red-400',
    ];
    // Neutral below 70%, warning up to the error level, error from it.
    $barColor = fn (float $percent, float $errorAt): string => match (true) {
        $percent >= $errorAt => 'bg-red-500 dark:bg-red-400',
        $percent >= 70 => 'bg-orange-400 dark:bg-warning',
        default => 'bg-neutral-400 dark:bg-white/40',
    };
    $skeleton = '<span class="block h-1.5 w-full max-w-24 animate-pulse rounded-full bg-neutral-200 dark:bg-white/[0.08]" aria-label="Loading"></span>';
@endphp

<div class="flex w-full min-w-0 flex-col gap-6">
    <x-slot:title>
        Usage | Coolify
    </x-slot>

    <livewire:dashboard.tabs active="usage" />

    <div class="min-w-0">
        <div class="flex items-center gap-2">
            <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Usage</h1>
            <x-helper label="About usage data" helper="CPU and memory over the last hour, from the last Sentinel report. Coolify reads them now from servers with an older Sentinel. Live values are on the Metrics page." />
        </div>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            CPU, memory, disk, and load of each server of your team.
        </p>
    </div>

    <div wire:init="loadLive"
        class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        @if ($hasServers)
            <x-table.toolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
                <x-slot:search>
                    <x-table.search placeholder="Search by name or IP" loading-target="search"
                        wire:model.live.debounce.300ms="search" />
                </x-slot:search>

                <x-table.filter :active-count="count($statuses)" reset-action="resetFilters">
                    <span class="{{ $groupLabel }}">Status</span>
                    @foreach (\App\Livewire\Fleet\Usage::STATUSES as $option => $label)
                        @php
                            $selected = in_array($option, $statuses, true);
                        @endphp
                        <button type="button" class="listbox-option" role="option" wire:key="status-option-{{ $option }}"
                            aria-selected="{{ $selected ? 'true' : 'false' }}"
                            wire:click="toggleStatus('{{ $option }}')">
                            <span class="truncate">{{ $label }}</span>
                            <span class="flex shrink-0 items-center gap-2">
                                <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{{ number_format($statusCounts[$option] ?? 0) }}</span>
                                <span class="{{ $checkbox($selected) }}">
                                    @if ($selected)
                                        <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                            <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8"
                                                stroke-linecap="round" stroke-linejoin="round" />
                                        </svg>
                                    @endif
                                </span>
                            </span>
                        </button>
                    @endforeach
                </x-table.filter>
            </x-table.toolbar>
        @endif

        @if (! $hasServers)
            <x-empty size="sm" icon-name="servers" title="No servers yet"
                description="Servers of your team show here with their CPU, memory, and disk usage." />
        @elseif ($rows->isEmpty())
            <x-empty size="sm" title="No matching servers" description="Try other filters, or reset them." />
        @else
            <div class="data-table">
                <div class="data-table-header usage-fleet-grid">
                    <span>Server</span>
                    <span>CPU <span class="font-normal">(1 h avg)</span></span>
                    <span>Memory</span>
                    <span>Disk</span>
                    <span class="usage-fleet-secondary">Load</span>
                    <span class="usage-fleet-tertiary">Action</span>
                </div>
                @foreach ($rows as $row)
                    @php
                        $server = $row['server'];
                        $summary = $row['summary'];
                        $hostUsage = $row['hostUsage'];
                        $memPercent = ($summary['memTotal'] ?? 0) > 0 ? $summary['memUsed'] / $summary['memTotal'] * 100 : null;
                        $cpuCount = $hostUsage['cpuCount'] ?? null;
                        $load15 = $summary['load15'] ?? null;
                        $metrics = [
                            [
                                'label' => 'CPU',
                                'value' => $hostUsage['cpuAvg'] ?? null,
                                'peak' => $hostUsage['cpuMax'] ?? null,
                                'detail' => isset($hostUsage['cpuMax']) ? '1 h avg · peak '.round($hostUsage['cpuMax']).'%' : '1 h avg',
                                'tooltip' => $row['hostUsageSource'],
                            ],
                            [
                                'label' => 'Memory',
                                'value' => $memPercent,
                                'peak' => $hostUsage['memMax'] ?? null,
                                'detail' => isset($hostUsage['memMax']) ? '1 h peak '.round($hostUsage['memMax']).'%' : null,
                                'tooltip' => $memPercent === null ? null : formatBytes($summary['memUsed']).' / '.formatBytes($summary['memTotal']).' · '.$row['summarySource'],
                            ],
                        ];
                    @endphp
                    <div wire:key="usage-{{ $server->uuid }}"
                        class="data-table-row usage-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                        <div class="flex min-w-0 items-center gap-2">
                            <span class="size-2 shrink-0 rounded-full {{ $dot[$row['state']['type']] }}"
                                data-tooltip="{{ $row['state']['label'] }}" aria-label="Server status: {{ $row['state']['label'] }}"></span>
                            <div class="min-w-0">
                                <a href="{{ route('server.show', ['server_uuid' => $server->uuid]) }}" {{ wireNavigate() }}
                                    class="block min-w-0 wrap-anywhere text-[12px] md:truncate font-medium text-neutral-950 hover:underline dark:text-fg"
                                    title="{{ $server->name }}">{{ $server->name }}</a>
                                <span class="block truncate {{ $muted }}">{{ $row['state']['label'] }}</span>
                            </div>
                        </div>

                        {{-- CPU (average of the last hour) and memory (now), each with the peak of the last hour --}}
                        @foreach ($metrics as $metric)
                            <div class="flex min-w-0 flex-col justify-center gap-1">
                                <span class="text-[12px] font-medium md:hidden">{{ $metric['label'] }}</span>
                                @if (! $row['metrics'])
                                    <span class="{{ $muted }}">{{ $row['state']['connected'] ? 'Metrics off' : '-' }}</span>
                                @elseif ($metric['value'] === null)
                                    @if ($row['pending'])
                                        {!! $skeleton !!}
                                    @else
                                        <span class="{{ $muted }}">No data</span>
                                    @endif
                                @else
                                    <div class="flex items-center gap-2" data-tooltip="{{ $metric['tooltip'] }}">
                                        <span class="relative h-1.5 w-full max-w-24 overflow-hidden rounded-full bg-neutral-100 dark:bg-white/[0.06]">
                                            <span class="block h-full rounded-full {{ $barColor($metric['value'], 90) }}"
                                                style="width: {{ min(100, max(0, $metric['value'])) }}%"></span>
                                            @if ($metric['peak'] !== null)
                                                <span class="absolute inset-y-0 w-0.5 -translate-x-full bg-neutral-700 dark:bg-white/70"
                                                    style="left: {{ min(100, max(2, $metric['peak'])) }}%" aria-hidden="true"></span>
                                            @endif
                                        </span>
                                        <span class="shrink-0 text-[12px] tabular-nums text-neutral-800 dark:text-fg">{{ round($metric['value']) }}%</span>
                                    </div>
                                    @if ($metric['detail'])
                                        <span class="truncate {{ $muted }} tabular-nums">{{ $metric['detail'] }}</span>
                                    @endif
                                @endif
                            </div>
                        @endforeach

                        <div class="flex min-w-0 flex-col justify-center gap-1">
                            <span class="text-[12px] font-medium md:hidden">Disk</span>
                            @if ($row['diskPercent'] === null)
                                @if ($row['pending'])
                                    {!! $skeleton !!}
                                @else
                                    <span class="{{ $muted }}">-</span>
                                @endif
                            @else
                                <div class="flex items-center gap-2"
                                    data-tooltip="{{ $row['diskAt'] ? 'As of '.$row['diskAt']->diffForHumans() : $row['summarySource'] }}">
                                    <span class="h-1.5 w-full max-w-24 overflow-hidden rounded-full bg-neutral-100 dark:bg-white/[0.06]">
                                        <span class="block h-full rounded-full {{ $barColor($row['diskPercent'], $row['threshold']) }}"
                                            style="width: {{ min(100, max(0, $row['diskPercent'])) }}%"></span>
                                    </span>
                                    <span class="shrink-0 text-[12px] tabular-nums text-neutral-800 dark:text-fg">{{ round($row['diskPercent']) }}%</span>
                                </div>
                                <span class="truncate {{ $muted }}">
                                    Alert at {{ $row['threshold'] }}%@if ($row['diskAt']) · {{ $row['diskAt']->diffForHumans() }}@endif
                                </span>
                            @endif
                        </div>

                        <span class="usage-fleet-secondary min-w-0 truncate text-[12px] tabular-nums {{ $load15 !== null && $cpuCount !== null && $load15 > $cpuCount ? 'font-medium text-orange-600 dark:text-warning' : 'text-neutral-600 dark:text-fg-dim' }}"
                            @if ($load15 !== null) data-tooltip="Load average of the last 15 minutes{{ $cpuCount !== null && $load15 > $cpuCount ? ', higher than the CPU count' : '' }}" @endif>
                            @if ($load15 !== null)
                                {{ number_format($load15, 2) }}@if ($cpuCount !== null) / {{ $cpuCount }} {{ str('core')->plural($cpuCount) }}@endif
                            @elseif ($row['metrics'] && $row['pending'])
                                {!! $skeleton !!}
                            @else
                                -
                            @endif
                        </span>

                        <span class="usage-fleet-tertiary min-w-0">
                            @if ($row['metrics'])
                                <a href="{{ route('metrics', ['server' => $server->uuid]) }}" {{ wireNavigate() }} class="{{ $link }}">Metrics</a>
                            @elseif ($row['canEnableMetrics'])
                                <a href="{{ route('server.sentinel', ['server_uuid' => $server->uuid]) }}" {{ wireNavigate() }} class="{{ $link }}">Turn on metrics</a>
                            @endif
                        </span>
                    </div>
                @endforeach
            </div>
        @endif
    </div>
</div>
