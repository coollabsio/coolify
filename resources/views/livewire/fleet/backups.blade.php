@php
    $checkbox = fn (bool $selected) => $selected
        ? 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
        : 'flex size-4 shrink-0 items-center justify-center rounded-[5px] border border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]';
    $groupLabel = 'px-2 pb-1 pt-2 text-[10px] font-medium uppercase tracking-wider text-neutral-400 dark:text-fg-faint';
    $muted = 'text-[11px] text-neutral-500 dark:text-fg-faint';
    $secondary = 'truncate text-[11px] text-neutral-600 dark:text-fg-dim';
    $link = 'text-[12px] font-medium text-neutral-800 underline decoration-neutral-400/40 underline-offset-4 transition-colors hover:text-neutral-950 hover:decoration-current dark:text-fg dark:decoration-white/25 dark:hover:decoration-current';
@endphp

<div class="flex w-full min-w-0 flex-col gap-6">
    <x-slot:title>
        Backups | Coolify
    </x-slot>

    <livewire:dashboard.tabs active="backups" />

    <div class="min-w-0">
        <h1 class="min-w-0 text-[24px]! leading-7! font-semibold! tracking-tight!">Backups</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">
            Which databases and storages of your team have backups, and whether they work.
        </p>
    </div>


    <div class="min-w-0 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        <x-table.toolbar class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
            <x-slot:search>
                <x-table.search placeholder="Search by name" loading-target="search"
                    wire:model.live.debounce.300ms="search" />
            </x-slot:search>

            <x-table.filter :active-count="count($statuses) + count($servers) + count($projects)" reset-action="resetFilters">
                <span class="{{ $groupLabel }}">Status</span>
                @foreach (\App\Enums\BackupCoverageStatus::cases() as $option)
                    @php
                        $selected = in_array($option->value, $statuses, true);
                    @endphp
                    <button type="button" class="listbox-option" role="option" wire:key="status-option-{{ $option->value }}"
                        aria-selected="{{ $selected ? 'true' : 'false' }}"
                        wire:click="toggleStatus('{{ $option->value }}')">
                        <x-status-badge :type="$option->badgeType()" :label="$option->label()" size="sm" />
                        <span class="flex shrink-0 items-center gap-2">
                            <span class="text-[11px] tabular-nums text-neutral-500 dark:text-fg-faint">{{ number_format($statusCounts[$option->value] ?? 0) }}</span>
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
                @if ($serverOptions !== [])
                    <span class="{{ $groupLabel }}">Server</span>
                    @foreach ($serverOptions as $uuid => $name)
                        @php
                            $selected = in_array($uuid, $servers, true);
                        @endphp
                        <button type="button" class="listbox-option" role="option" wire:key="server-option-{{ $uuid }}"
                            aria-selected="{{ $selected ? 'true' : 'false' }}"
                            wire:click="toggleServer({{ \Illuminate\Support\Js::from($uuid) }})">
                            <span class="truncate" title="{{ $name }}">{{ $name }}</span>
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
                @endif
                @if ($projectOptions !== [])
                    <span class="{{ $groupLabel }}">Project</span>
                    @foreach ($projectOptions as $uuid => $name)
                        @php
                            $selected = in_array($uuid, $projects, true);
                        @endphp
                        <button type="button" class="listbox-option" role="option" wire:key="project-option-{{ $uuid }}"
                            aria-selected="{{ $selected ? 'true' : 'false' }}"
                            wire:click="toggleProject({{ \Illuminate\Support\Js::from($uuid) }})">
                            <span class="truncate" title="{{ $name }}">{{ $name }}</span>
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
                @endif
            </x-table.filter>
        </x-table.toolbar>

        <div class="relative">
            <x-table.loading target="search,toggleStatus,toggleServer,toggleProject,resetFilters,previousPage,nextPage,gotoPage,perPage" />

            @if ($items->isEmpty())
                @if (! $hasResources)
                    <x-empty size="sm" icon-name="database" title="Nothing to back up yet"
                        description="Databases of your team and storages with a backup schedule show here." />
                @elseif ($hasFilters)
                    <x-empty size="sm" title="No matching backups" description="Try other filters, or reset them." />
                @endif
            @else
                <div class="data-table">
                    <div class="data-table-header backups-fleet-grid">
                        <span>Resource</span>
                        <span class="backups-fleet-secondary">Server</span>
                        <span>Status</span>
                        <span class="backups-fleet-tertiary">Last success</span>
                        <span class="backups-fleet-secondary">Destination</span>
                        <span class="backups-fleet-secondary">Schedules</span>
                        <span class="backups-fleet-tertiary">Action</span>
                    </div>
                    @foreach ($items as $row)
                        @php
                            $status = $row['status'];
                            $notCovered = $status === \App\Enums\BackupCoverageStatus::NotCovered;
                        @endphp
                        <div wire:key="backup-{{ $row['key'] }}"
                            class="data-table-row backups-fleet-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                            <div class="flex min-w-0 items-center gap-2">
                                <span class="flex size-5 shrink-0 items-center justify-center overflow-hidden rounded text-neutral-500 dark:text-fg-dim">
                                    <x-resource-logo :resource="$row['resource']" icon-class="size-3.5" />
                                </span>
                                <div class="min-w-0">
                                    @if ($row['url'])
                                        <a href="{{ $row['url'] }}" {{ wireNavigate() }}
                                            class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 hover:underline dark:text-fg"
                                            title="{{ $row['name'] }}">{{ $row['name'] }}</a>
                                    @else
                                        <span class="block min-w-0 truncate text-[12px] font-medium text-neutral-950 dark:text-fg"
                                            title="{{ $row['name'] }}">{{ $row['name'] }}</span>
                                    @endif
                                    <span class="block truncate {{ $muted }}"
                                        title="{{ $row['typeLabel'] }} · {{ $row['project']?->name }} / {{ $row['environment']?->name }}">{{ $row['typeLabel'] }} · {{ $row['project']?->name }} / {{ $row['environment']?->name }}</span>
                                </div>
                            </div>

                            <span class="backups-fleet-secondary {{ $secondary }}" title="{{ $row['server']?->name }}">{{ $row['server']?->name }}</span>

                            <div class="flex min-w-0 flex-col items-start justify-center gap-0.5">
                                <x-status-badge :type="$status->badgeType()" :label="$status->label()" />
                                @if ($row['lastRunStatus'] === 'running')
                                    <span class="{{ $muted }}">Running now</span>
                                @endif
                            </div>

                            <span class="backups-fleet-tertiary {{ $muted }}"
                                @if ($row['lastSuccessAt']) title="{{ $row['lastSuccessAt']->toDayDateTimeString() }}" @endif>
                                @if ($row['lastSuccessAt'])
                                    {{ $row['lastSuccessAt']->diffForHumans() }}
                                @elseif ($row['schedules'] > 0)
                                    Never
                                @else
                                    -
                                @endif
                            </span>

                            <span class="backups-fleet-secondary {{ $secondary }}">
                                {{ $row['schedules'] === 0 ? '-' : ($row['s3'] ? 'S3' : 'Local') }}
                            </span>

                            <span class="backups-fleet-secondary {{ $secondary }} tabular-nums"
                                title="{{ $row['enabledSchedules'] }} of {{ $row['schedules'] }} enabled">{{ $row['enabledSchedules'] }}/{{ $row['schedules'] }}</span>

                            <span class="backups-fleet-tertiary min-w-0">
                                @if ($row['url'])
                                    <a href="{{ $row['url'] }}" {{ wireNavigate() }} class="{{ $link }}">{{ $notCovered ? 'Add schedule' : 'Open' }}</a>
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
                <x-page-size-select model="perPage" livewire storage-key="coolify.page-size.backups-fleet" :selected="$perPage" />
            </x-slot:pageSize>
        </x-table-pagination>

        <div class="border-t border-neutral-200 px-4 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
            Volumes and directories show here only when they have a backup schedule.
        </div>
    </div>
</div>
