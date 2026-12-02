@php
    $checkbox = fn (bool $selected) => $selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    $groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
    $muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    $secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
    $chip = 'inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-medium ring-1 ring-inset transition-colors';
    $chipIdle = 'bg-white text-neutral-700 ring-neutral-200 hover:bg-neutral-50 dark:bg-white/[0.035] dark:text-fg-dim dark:ring-white/[0.08] dark:hover:bg-white/[0.06]';
    $chipSelected = 'bg-coollabs/10 text-coollabs ring-coollabs/25 dark:bg-brand/15 dark:text-brand-light dark:ring-brand-light/25';
    $link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
    $categoryLabels = \App\Services\Security\TeamSecurity::CATEGORIES;
@endphp

<div class="flex w-full min-w-0 flex-col gap-6">
    <x-slot:title>
        Security | Coolify
    </x-slot>

    <livewire:dashboard.tabs active="security" />

    <div class="min-w-0">
        <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Security</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            What to fix on your servers, resources, and team, most severe first.
        </p>
    </div>

    @if ($hasFindings)
        <div class="flex min-w-0 flex-wrap items-center gap-2" role="group" aria-label="Filter by severity">
            @foreach (\App\Enums\SecurityFindingSeverity::cases() as $severity)
                @php
                    $selected = in_array($severity->value, $severities, true);
                    $count = $severityCounts[$severity->value] ?? 0;
                @endphp
                <button type="button" wire:key="severity-chip-{{ $severity->value }}"
                    wire:click="toggleSeverity('{{ $severity->value }}')" aria-pressed="{{ $selected ? 'true' : 'false' }}"
                    class="{{ $chip }} {{ $selected ? $chipSelected : $chipIdle }} {{ $count === 0 && ! $selected ? 'opacity-60' : '' }}">
                    <x-status-badge :type="$severity->badgeType()" :label="$severity->label()" size="sm" class="text-inherit!" />
                    <span class="tabular-nums">{{ number_format($count) }}</span>
                </button>
            @endforeach
        </div>
    @endif

    <div class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <x-table.toolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
            <x-slot:search>
                <x-table.search placeholder="Search findings" loading-target="search"
                    wire:model.live.debounce.300ms="search" />
            </x-slot:search>

            <x-table.filter :active-count="count($categories)" reset-action="resetFilters">
                <span class="{{ $groupLabel }}">Category</span>
                @foreach ($categoryLabels as $value => $label)
                    @php
                        $selected = in_array($value, $categories, true);
                    @endphp
                    <button type="button" class="listbox-option" role="option" wire:key="category-option-{{ $value }}"
                        aria-selected="{{ $selected ? 'true' : 'false' }}"
                        wire:click="toggleCategory('{{ $value }}')">
                        <span class="truncate">{{ $label }}</span>
                        <span class="{{ $checkbox($selected) }}">
                            @if ($selected)
                                <svg class="size-3" viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                    <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8"
                                        stroke-linecap="round" stroke-linejoin="round" />
                                </svg>
                            @endif
                        </span>
                    </button>
                @endforeach
            </x-table.filter>
        </x-table.toolbar>

        <div class="relative">
            <x-table.loading target="search,toggleSeverity,toggleCategory,resetFilters,previousPage,nextPage,gotoPage,perPage" />

            @if ($items->isEmpty())
                @if (! $hasFindings)
                    <x-empty size="sm" icon-name="check-circle" title="No findings"
                        description="Your servers, resources, and team pass every security check." />
                @elseif ($hasFilters)
                    <x-empty size="sm" title="No matching findings" description="Try other filters, or reset them." />
                @endif
            @else
                <div class="data-table">
                    <div class="data-table-header security-fleet-grid">
                        <span>Severity</span>
                        <span>Finding</span>
                        <span class="security-fleet-tertiary">Subject</span>
                        <span class="security-fleet-secondary">Category</span>
                        <span class="security-fleet-tertiary">Action</span>
                    </div>
                    @foreach ($items as $finding)
                        <div wire:key="finding-{{ $finding['key'] }}"
                            class="data-table-row security-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                            <div class="flex min-w-0 items-center">
                                <x-status-badge :type="$finding['severity']->badgeType()" :label="$finding['severity']->label()" />
                            </div>

                            <div class="min-w-0">
                                <span class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg"
                                    title="{{ $finding['title'] }}">{{ $finding['title'] }}</span>
                                @if ($finding['detail'])
                                    <span class="block truncate {{ $muted }}" title="{{ $finding['detail'] }}">{{ $finding['detail'] }}</span>
                                @endif
                            </div>

                            <span class="security-fleet-tertiary min-w-0">
                                @if ($finding['subjectUrl'])
                                    <a href="{{ $finding['subjectUrl'] }}" {{ wireNavigate() }}
                                        class="block min-w-0 truncate text-[12px] text-neutral-800 hover:underline dark:text-fg-dim"
                                        title="{{ $finding['subject'] }}">{{ $finding['subject'] }}</a>
                                @else
                                    <span class="block {{ $secondary }}" title="{{ $finding['subject'] }}">{{ $finding['subject'] }}</span>
                                @endif
                            </span>

                            <span class="security-fleet-secondary {{ $secondary }}">{{ $categoryLabels[$finding['category']] }}</span>

                            <span class="security-fleet-tertiary min-w-0">
                                @if ($finding['actionUrl'])
                                    <a href="{{ $finding['actionUrl'] }}" {{ wireNavigate() }} class="{{ $link }}">{{ $finding['actionLabel'] ?? 'Open' }}</a>
                                @endif
                            </span>
                        </div>
                    @endforeach
                </div>
            @endif
        </div>

        <x-table-pagination :from="$items->firstItem() ?? 0" :to="$items->lastItem() ?? 0" :total="$items->total()"
            :current-page="$items->currentPage()" :last-page="$items->lastPage()"
            wire-target="previousPage,nextPage,perPage" previous-action="previousPage" next-action="nextPage">
            <x-slot:pageSize>
                <x-page-size-select model="perPage" livewire storage-key="coolify.page-size.security-fleet" :selected="$perPage" />
            </x-slot:pageSize>
        </x-table-pagination>
    </div>
</div>
