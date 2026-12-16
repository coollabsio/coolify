<nav wire:poll.10000ms="checkStatus" class="w-full max-w-none">
    @php
        $stopProgress = \App\Support\StopProgress::of($database);
    @endphp
    @teleport('#resource-star-slot-mobile')
        <livewire:star-toggle :resource="$database" :wire:key="'star-mobile-'.$database->getMorphClass().'-'.$database->uuid" />
    @endteleport
    @teleport('#configuration-warning-hud-slot')
        <div><x-project-config.hud-chip :resource="$database" /></div>
    @endteleport
    @teleport('#configuration-warning-hud-slot-mobile')
        <div><x-project-config.hud-chip :resource="$database" /></div>
    @endteleport
    @php
        $databasePageItems = [
            [
                'label' => 'Settings',
                'route' => 'project.database.configuration',
                'active' => request()->routeIs('project.database.configuration')
                    || request()->routeIs('project.database.environment-variables')
                    || request()->routeIs('project.database.servers')
                    || request()->routeIs('project.database.persistent-storage')
                    || request()->routeIs('project.database.healthcheck')
                    || request()->routeIs('project.database.webhooks')
                    || request()->routeIs('project.database.resource-limits')
                    || request()->routeIs('project.database.resource-operations')
                    || request()->routeIs('project.database.metrics')
                    || request()->routeIs('project.database.tags')
                    || request()->routeIs('project.database.danger'),
            ],
            [
                'label' => 'Backups',
                'route' => 'project.database.backup.index',
                'active' => request()->routeIs('project.database.backup.*'),
                'visible' => $database->isBackupSolutionAvailable(),
            ],
            [
                'label' => 'Runtime Logs',
                'route' => 'project.database.logs',
                'active' => request()->routeIs('project.database.logs'),
                'navigate' => false,
            ],
            [
                'label' => 'Terminal',
                'route' => 'project.database.command',
                'active' => request()->routeIs('project.database.command'),
                'navigate' => false,
                'visible' => auth()->user()?->can('canAccessTerminal'),
            ],
        ];

        $databasePageItems = array_values(array_filter(
            $databasePageItems,
            fn (array $item): bool => $item['visible'] ?? true,
        ));

        $databaseStatus = str($database->status ?? 'exited');
    @endphp

    <livewire:project.shared.configuration-checker :resource="$database" />

    <x-process-dialog @startdatabase.window="processDialogOpen = true" closeWithX>
        <x-slot:title>Database Startup Logs</x-slot:title>
        <x-slot:content>
            <div wire:ignore class="flex h-full min-h-0 min-w-0 max-w-full flex-col">
                <livewire:activity-monitor fullHeight />
            </div>
        </x-slot:content>
    </x-process-dialog>

    <div x-data="{ busy: false }" @database-busy.window="busy = true"
        @database-action-finished.window="busy = false">
        {{-- Below xl: the title and the resource actions share one row. --}}
        <div class="mb-3 flex w-full min-w-0 items-start gap-3 xl:hidden">
            <div class="min-w-0 flex-1">
                <div class="flex min-w-0 flex-col items-start gap-2">
                    <h1 class="min-w-0 max-w-full truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">
                        {{ $database->name }}
                    </h1>
                    <div class="relative flex w-full min-w-0 items-center gap-2">
                        <x-status-summary :stop-progress="$stopProgress" :status="$database->status" title="Database status"
                            :healthcheck-url="route('project.database.healthcheck', $parameters)" />
                        @if ($isDeploymentProgress)
                            <x-deploying-indicator label="Working" />
                        @endif
                    </div>
                    <div class="flex w-full flex-wrap gap-1">
                        <x-application.restart-limit-warning :application="$database" />
                    </div>
                </div>
            </div>

            <div class="shrink-0">
                @if ($database->server_status)
                    @can('deploy', $database)
                        <x-split-action id="database-mobile-actions">
                            @if (! $databaseStatus->startsWith('exited'))
                                <x-slot:main x-bind:disabled="busy"
                                    @click="document.getElementById('database-restart-trigger')?.click()">
                                    <x-loading-on-button x-show="busy" x-cloak />
                                    <x-reicon name="restart" class="size-3.5" x-show="!busy" />
                                    <span x-text="busy ? 'Restarting…' : 'Restart'">Restart</span>
                                </x-slot:main>
                                <button type="button" class="listbox-option justify-start! gap-2.5!"
                                    @click="open = false; document.getElementById('database-stop-trigger')?.click()" role="menuitem">
                                    <x-reicon name="stop-circle" class="size-3.5 text-error" />
                                    Stop
                                </button>
                            @else
                                <x-slot:main x-bind:disabled="busy" @click="busy = true; $wire.dispatch('startEvent')">
                                    <x-loading-on-button x-show="busy" x-cloak />
                                    <x-reicon name="play-circle" class="size-3.5" x-show="!busy" />
                                    <span x-text="busy ? 'Starting…' : 'Start'">Start</span>
                                </x-slot:main>
                            @endif
                        </x-split-action>
                    @endcan
                @endif

            </div>
        </div>

        @teleport('#resource-action-hud-slot')
        <div class="hidden w-full items-center xl:flex xl:w-auto">
            <div
                class="resource-heading-navbar application-heading-actions flex w-auto min-w-0 items-center justify-end gap-1 overflow-visible">
                <div class="resource-heading-actions flex shrink-0 items-center gap-1">
                    @if ($isDeploymentProgress)
                        <x-deploying-indicator label="Working" class="mr-1" />
                    @endif
                    @if ($database->server_status)
                        @can('deploy', $database)
                            <x-split-action id="database-desktop-actions">
                                @if (! $databaseStatus->startsWith('exited'))
                                    <x-slot:main x-bind:disabled="busy"
                                        @click="document.getElementById('database-restart-trigger')?.click()">
                                        <x-loading-on-button x-show="busy" x-cloak />
                                        <x-reicon name="restart" class="size-3.5" x-show="!busy" />
                                        <span x-text="busy ? 'Restarting…' : 'Restart'">Restart</span>
                                    </x-slot:main>
                                    <button type="button" class="listbox-option justify-start! gap-2.5!"
                                        @click="open = false; document.getElementById('database-stop-trigger')?.click()" role="menuitem">
                                        <x-reicon name="stop-circle" class="size-3.5 text-error" />
                                        Stop
                                    </button>
                                @else
                                    <x-slot:main x-bind:disabled="busy" @click="busy = true; $wire.dispatch('startEvent')">
                                        <x-loading-on-button x-show="busy" x-cloak />
                                        <x-reicon name="play-circle" class="size-3.5" x-show="!busy" />
                                        <span x-text="busy ? 'Starting…' : 'Start'">Start</span>
                                    </x-slot:main>
                                @endif
                            </x-split-action>
                        @endcan
                    @else
                        <x-status-badge status="Server unavailable" type="error" />
                    @endif
                </div>
            </div>
        </div>
        @endteleport

    </div>

    @if ($database->server_status)
        <div class="hidden" aria-hidden="true">
            <x-modal-confirmation title="Confirm Database Restart?" buttonTitle="Restart"
                submitAction="restartEvent" :actions="[
                    'This database will be unavailable during the restart.',
                    'If the database is currently in use, data could be lost.',
                ]" :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Restart Database"
                :dispatchAction="true">
                <x-slot:trigger>
                    <button id="database-restart-trigger" type="button">Restart</button>
                </x-slot:trigger>
            </x-modal-confirmation>
            <x-modal-confirmation title="Confirm Database Stopping?" buttonTitle="Stop" submitAction="stop"
                :checkboxes="$checkboxes" :actions="[
                    'This database will be stopped.',
                    'If the database is currently in use, data could be lost.',
                    'Non-persistent containers, networks, and unused images will be removed.',
                ]" :confirmWithText="false" :confirmWithPassword="false"
                step1ButtonText="Continue" step2ButtonText="Confirm">
                <x-slot:trigger>
                    <button id="database-stop-trigger" type="button">Stop</button>
                </x-slot:trigger>
            </x-modal-confirmation>
        </div>
    @endif

    @script
        <script>
            $wire.$on('startEvent', async () => {
                if (await $wire.$call('checkDeployments')) {
                    // An operation is already running: reopen its live log.
                    $wire.$call('reopenDeployment');
                    window.dispatchEvent(new CustomEvent('database-action-finished'));
                    return;
                }
                // start() opens the log dialog only when the start was queued.
                try {
                    await $wire.$call('start');
                } finally {
                    window.dispatchEvent(new CustomEvent('database-action-finished'));
                }
            });
            $wire.$on('restartEvent', async () => {
                if (await $wire.$call('checkDeployments')) {
                    // An operation is already running: reopen its live log.
                    $wire.$call('reopenDeployment');
                    return;
                }
                window.dispatchEvent(new CustomEvent('database-busy'));
                // restart() opens the log dialog only when the restart was queued.
                try {
                    await $wire.$call('restart');
                } finally {
                    window.dispatchEvent(new CustomEvent('database-action-finished'));
                }
            });
        </script>
    @endscript
</nav>
