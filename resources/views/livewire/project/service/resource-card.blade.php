@php
        [$statusType, $statusLabel] = match (true) {
            str($resource->status)->contains('running') && ! str($resource->status)->contains(['starting', 'unhealthy']) => ['success', formatContainerStatus($resource->status)],
            str($resource->status)->contains(['running', 'starting', 'restarting', 'degraded']) => ['warning', formatContainerStatus($resource->status)],
            default => ['error', formatContainerStatus($resource->status)],
        };
        $resourceName = $resource->human_name
            ? Str::headline($resource->human_name)
            : Str::headline($resource->name);
@endphp

<x-modal-input title="{{ $resourceName }}"
    subtitle="{{ $isApplication ? 'Identity, image, and public access for this compose application.' : 'Identity, image, and public access for this compose database.' }}"
    :contentClicks="false" :wireIgnore="false" isLarge>
    <x-slot:content>
    <div x-data="{
        openSettings(event) {
            if (event.target.closest('a, button, [role=menu]')) {
                return;
            }
            modalOpen = true;
        }
    }">

    <div x-cloak x-show="viewMode === 'grid'"
        class="group flex min-w-0 flex-col overflow-hidden rounded-[10px] border border-neutral-200 bg-white transition-[border-color,background-color,box-shadow] hover:border-neutral-300 hover:shadow-sm dark:border-white/[0.07] dark:bg-surface dark:hover:border-white/[0.12] dark:hover:bg-white/[0.035]">
        <div class="flex min-w-0 flex-1 items-start gap-3 p-4">
        <div
            class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
            <x-reicon :name="$isDatabase ? 'database' : 'grid'" class="size-4" />
        </div>
        <div class="min-w-0 flex-1">
            <div class="flex min-w-0 items-start justify-between gap-3">
                <div class="min-w-0">
                    <div class="truncate text-sm font-semibold text-black dark:text-fg">{{ $resourceName }}</div>
                    <div class="mt-0.5 truncate font-mono text-xs text-neutral-500 dark:text-fg-faint">
                        {{ $resource->image }}
                    </div>
                </div>
                @if ($resource->is_removed_from_compose)
                <span class="inline-flex h-6 max-w-full items-center gap-1.5 whitespace-nowrap rounded-full border border-red-200 bg-red-50 px-2 text-xs font-medium leading-none text-red-700 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-300">
                    <span class="size-1.5 shrink-0 rounded-full bg-red-500"></span>
                    <span class="truncate">Not in Compose file</span>
                </span>
            @else
                <x-status-badge :status="$statusLabel" :type="$statusType" />
            @endif
                <x-application.restart-limit-warning :application="$resource" />
            </div>

            @if ($resource->is_removed_from_compose)
                <p class="mt-2 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                    This resource is not in the Docker Compose file. Add it back to use it again, or delete it in its settings.
                </p>
            @elseif ($resource->configuration_required)
                <div class="mt-2">
                    <x-status-badge status="Configuration required" type="warning" />
                </div>
            @elseif ($resource->description)
                <p class="mt-2 line-clamp-2 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                    {{ $resource->description }}
                </p>
            @endif

        </div>
        </div>

        <div
            class="flex items-center justify-end gap-1 border-t border-neutral-200 bg-neutral-50 px-3 py-2 dark:border-white/[0.06] dark:bg-white/[0.02]">
        @if ($isDatabase && ($resource->isBackupSolutionAvailable() || $resource->is_migrated))
            <a class="icon-button" title="Service backups" aria-label="Service backups" {{ wireNavigate() }}
                href="{{ route('project.service.volume-backups.index', $parameters) }}">
                <x-reicon name="database" class="size-4" />
            </a>
        @endif
        @if ($isApplication && $resource->fqdn)
            @can('update', $service)
                <a class="icon-button" title="Manage domains" aria-label="Manage domains" {{ wireNavigate() }}
                    href="{{ route('project.service.domains', $parameters) }}">
                    <x-reicon name="globe" class="size-4" />
                </a>
            @endcan
        @endif
        <button type="button" class="icon-button" title="Resource settings" aria-label="Resource settings"
            @click="modalOpen = true">
            <x-reicon name="settings" class="size-4" />
        </button>
        @if (str($resource->status)->contains('running'))
            @can('deploy', $service)
                <x-modal-confirmation
                    :title="$isApplication ? 'Confirm Service Application Restart?' : 'Confirm Service Database Restart?'"
                    buttonTitle="Restart" submitAction="restart" :actions="$isApplication
                        ? ['The selected service application will be unavailable during the restart.']
                        : ['This service database will be unavailable during the restart.']"
                    :confirmWithText="false" :confirmWithPassword="false"
                    :step2ButtonText="$isApplication ? 'Restart Service Container' : 'Restart Database'" />
            @endcan
        @endif
        </div>
    </div>

    <div x-cloak x-show="viewMode === 'table'"
        x-on:click="openSettings($event)" x-on:keydown.enter="openSettings($event)"
        role="link" tabindex="0" aria-label="Open {{ $resourceName }} settings"
        class="grid min-h-14 min-w-[48rem] cursor-pointer grid-cols-[minmax(14rem,1fr)_minmax(12rem,1fr)_12rem_5rem] items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 hover:bg-neutral-50 focus-visible:outline-2 focus-visible:outline-offset-[-2px] focus-visible:outline-primary dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
        <div class="flex min-w-0 items-center gap-3">
            <div
                class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 dark:bg-white/[0.06] dark:text-fg-dim">
                <x-reicon :name="$isDatabase ? 'database' : 'grid'" class="size-4" />
            </div>
            <div class="min-w-0">
                <div class="truncate text-[13px] font-semibold text-black dark:text-fg">{{ $resourceName }}</div>
            </div>
        </div>
        <div class="truncate font-mono text-xs text-neutral-500 dark:text-fg-faint">
            {{ $resource->image }}
        </div>
        <div class="flex flex-wrap items-center gap-1"
            @if ($resource->is_removed_from_compose) title="Not in the Docker Compose file. Add it back to use it again, or delete it in its settings." @endif>
            @if ($resource->is_removed_from_compose)
                <span class="inline-flex h-6 max-w-full items-center gap-1.5 whitespace-nowrap rounded-full border border-red-200 bg-red-50 px-2 text-xs font-medium leading-none text-red-700 dark:border-red-500/30 dark:bg-red-500/15 dark:text-red-300">
                    <span class="size-1.5 shrink-0 rounded-full bg-red-500"></span>
                    <span class="truncate">Not in Compose file</span>
                </span>
            @else
                <x-status-badge :status="$statusLabel" :type="$statusType" />
            @endif
            <x-application.restart-limit-warning :application="$resource" />
        </div>
        @php
            $hasBackupsAction = $isDatabase && ($resource->isBackupSolutionAvailable() || $resource->is_migrated);
            $hasDomainsAction = $isApplication && $resource->fqdn && auth()->user()?->can('update', $service);
        @endphp
        <div class="flex items-center justify-end">
            @if ($hasBackupsAction || $hasDomainsAction)
                <x-table.row-actions label="Resource actions">
                    @if ($hasBackupsAction)
                        <x-table.row-action :href="route('project.service.volume-backups.index', $parameters)">Backups</x-table.row-action>
                    @endif
                    @if ($hasDomainsAction)
                        <x-table.row-action :href="route('project.service.domains', $parameters)">Domains</x-table.row-action>
                    @endif
                    <x-table.row-action @click="modalOpen = true">Settings</x-table.row-action>
                </x-table.row-actions>
            @else
                <button type="button" class="icon-button" title="Resource settings" aria-label="Resource settings"
                    @click="modalOpen = true">
                    <x-reicon name="settings" class="size-4" />
                </button>
            @endif
        </div>
    </div>
    </div>
    </x-slot:content>

    @if ($isApplication)
        <livewire:project.service.index :serviceApplication="$resource" :embedded="true"
            wire:key="service-application-settings-{{ $resource->id }}" lazy />
    @else
        <livewire:project.service.index :serviceApplication="$resource" :embedded="true"
            wire:key="service-database-settings-{{ $resource->id }}" lazy />
    @endif
</x-modal-input>
