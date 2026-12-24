@props([
    'status',
    'title' => 'Application status',
    'containerName' => 'Container',
    'align' => 'left',
    'healthcheckUrl' => null,
    'stopProgress' => null, // StopProgress::of(): a stop that runs replaces the label with a countdown
])

@php
    $rawStatus = str((string) $status)->lower()->trim()->value();
    $statusParts = explode(':', $rawStatus);
    $containerStatus = $statusParts[0] ?? 'unknown';
    $healthStatus = $statusParts[1] ?? null;
    $monitoringExcluded = in_array('excluded', $statusParts, true);

    if ($healthStatus === null && preg_match('/^([^()]+)\(([^)]+)\)$/', $rawStatus, $matches)) {
        $containerStatus = trim($matches[1]);
        $healthStatus = trim($matches[2]);
    }

    // A cluster resource before its first deployment: a neutral state, not an error.
    $notDeployed = $containerStatus === 'not deployed';
    $containerLabel = $notDeployed ? 'Not deployed' : str($containerStatus ?: 'unknown')->headline()->value();
    $healthLabel = match (true) {
        $monitoringExcluded => 'Monitoring disabled',
        $healthStatus === 'healthy' => 'Healthy',
        $healthStatus === 'unhealthy' => 'Unhealthy',
        $healthStatus === 'starting' => 'Starting',
        $healthStatus === 'restarting' => 'Restarting',
        default => 'Not configured',
    };

    $containerType = match (true) {
        $notDeployed => 'neutral',
        str($containerStatus)->startsWith('running') => 'success',
        str($containerStatus)->startsWith(['starting', 'restarting', 'degraded']) => 'warning',
        default => 'error',
    };

    $healthType = match (true) {
        $monitoringExcluded => 'warning',
        $healthStatus === 'healthy' => 'success',
        in_array($healthStatus, ['unhealthy', 'restarting'], true) => 'error',
        default => 'warning',
    };

    [$summaryLabel, $summaryType] = match (true) {
        $notDeployed => [$containerLabel, 'neutral'],
        $containerType === 'error' => [$containerLabel, 'error'],
        str($containerStatus)->startsWith('degraded') => ['Degraded', 'warning'],
        $healthType === 'error' => ['Degraded', 'error'],
        $containerType === 'warning' => [$containerLabel, 'warning'],
        $monitoringExcluded => ["{$containerLabel} (monitoring disabled)", 'warning'],
        $healthStatus === 'starting' => ["{$containerLabel} (healthcheck starting)", 'warning'],
        $healthType === 'warning' => ["{$containerLabel} (no healthcheck)", 'warning'],
        default => [$containerLabel, 'success'],
    };
@endphp

<div class="relative shrink-0 not-first:ml-1.5" x-data="{ open: false }" @click.outside="open = false"
    @keydown.escape.window="open = false">
    <x-status-badge as="button" dynamic @click="open = !open" x-bind:aria-expanded="open" aria-haspopup="menu"
        class="cursor-pointer">
        @if ($stopProgress)
            @php
                // Seconds left at render time, so the countdown does not depend on the clock of the browser.
                $stopSecondsLeft = max(0, $stopProgress['timeout'] - (now()->getTimestamp() - $stopProgress['started_at']));
            @endphp
            <span class="relative flex size-1.5 shrink-0">
                <span class="absolute inline-flex size-full rounded-full bg-warning opacity-75 motion-safe:animate-ping"></span>
                <span class="relative inline-flex size-1.5 rounded-full bg-warning"></span>
            </span>
            <span wire:ignore wire:key="stop-progress-{{ $stopProgress['started_at'] }}"
                title="Docker waits up to {{ $stopProgress['timeout'] }} seconds for the containers to shut down, then kills them."
                x-data="{
                    endsAt: Date.now() + {{ $stopSecondsLeft }} * 1000,
                    left: {{ $stopSecondsLeft }},
                    timer: null,
                    init() { this.timer = setInterval(() => this.left = Math.max(0, Math.ceil((this.endsAt - Date.now()) / 1000)), 1000) },
                    destroy() { clearInterval(this.timer) },
                }"
                x-text="left > 0 ? `Stopping ${ {{ $stopProgress['timeout'] }} - left }/{{ $stopProgress['timeout'] }}s` : 'Stopping'">Stopping</span>
        @else
            <span @class([
                'size-1.5 shrink-0 rounded-full',
                'bg-success' => $summaryType === 'success',
                'bg-warning' => $summaryType === 'warning',
                'bg-error' => $summaryType === 'error',
                'bg-neutral-400 dark:bg-neutral-500' => $summaryType === 'neutral',
            ])></span>
            <span>{{ $summaryLabel }}</span>
        @endif
        <span class="inline-flex transition-transform" :class="open && 'rotate-180'">
            <x-reicon name="chevron-down" class="size-3 opacity-55" />
        </span>
    </x-status-badge>

    <div x-cloak x-show="open" x-transition.origin.top.{{ $align === 'right' ? 'right' : 'left' }}
        @class([
            'listbox-panel top-8! z-[90]! w-[min(16rem,calc(100vw-1.5rem))]! min-w-0! sm:w-64! sm:min-w-64!',
            'right-auto! left-0!' => $align !== 'right',
            'left-auto! right-0!' => $align === 'right',
        ]) role="menu">
        <div class="px-3 py-2 text-[11px] font-medium text-neutral-400 dark:text-fg-faint">{{ $title }}</div>
        <div class="listbox-option cursor-default! gap-2.5!">
            <span @class([
                'size-1.5 shrink-0 rounded-full',
                'bg-success' => $containerType === 'success',
                'bg-warning' => $containerType === 'warning',
                'bg-error' => $containerType === 'error',
                'bg-neutral-400 dark:bg-neutral-500' => $containerType === 'neutral',
            ])></span>
            <span class="flex-1">{{ $containerName }}</span>
            <span>{{ $containerLabel }}</span>
        </div>
        @php
            $healthDot = [
                'size-1.5 shrink-0 rounded-full',
                'bg-success' => $healthType === 'success',
                'bg-warning' => $healthType === 'warning',
                'bg-error' => $healthType === 'error',
            ];
            $healthHelper = 'No healthcheck is configured, so Coolify can only report the container state. Traffic can still be routed to the container, but Coolify cannot verify that the application inside it is ready to receive requests.';
        @endphp
        @if ($healthcheckUrl)
            <div class="listbox-option gap-0! p-0!">
                <a href="{{ $healthcheckUrl }}" {{ wireNavigate() }} role="menuitem"
                    class="flex min-h-8 flex-1 items-center gap-2.5 px-2 py-1.5">
                    <span @class($healthDot)></span>
                    <span class="flex-1">Healthcheck</span>
                    <span>{{ $healthLabel }}</span>
                </a>
                @if ($healthLabel === 'Not configured')
                    <span class="inline-flex pr-2">
                        <x-helper label="About unconfigured healthchecks" :helper="$healthHelper" />
                    </span>
                @endif
            </div>
        @else
            <div class="listbox-option cursor-default! gap-2.5!">
                <span @class($healthDot)></span>
                <span class="flex-1">Healthcheck</span>
                <span class="inline-flex items-center gap-1.5">
                    {{ $healthLabel }}
                    @if ($healthLabel === 'Not configured')
                        <x-helper label="About unconfigured healthchecks" :helper="$healthHelper" />
                    @endif
                </span>
            </div>
        @endif
    </div>
</div>
