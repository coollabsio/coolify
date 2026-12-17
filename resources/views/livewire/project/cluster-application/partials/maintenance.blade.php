{{-- Maintenance mode (decision 0052), with the look of the v4 section in livewire/project/shared/maintenance. --}}
@php
    $maintenanceBlockedReason = match (true) {
        $isMaintenanceEnabled => null,
        $maintenanceUnsupportedServers !== [] => 'Upgrade Sentinel on '.implode(', ', $maintenanceUnsupportedServers).' first.',
        ! $workload->hasIngressRoutes() => 'Add a domain first.',
        default => null,
    };
@endphp
<form wire:submit="saveMaintenancePage">
    @can('update', $workload)
        <x-unsaved-bar action="saveMaintenancePage" targets="maintenancePage" />
    @endcan
    <x-application.settings-section id="maintenance-section" title="Maintenance mode"
        helper="Show a maintenance page with a 503 status on all domains of this application. The containers keep running, and the change applies without a redeploy.">
        <x-slot:badges>
            {{-- The inline wrapper puts the badge text on the same line as the title text. --}}
            <span>
                @if ($isMaintenanceEnabled)
                    <x-status-badge label="On" type="success" />
                @else
                    <x-status-badge label="Off" type="neutral" />
                @endif
            </span>
        </x-slot:badges>
        @can('update', $workload)
            <x-slot:actions>
                <x-modal-confirmation wire:key="maintenance-toggle-{{ $isMaintenanceEnabled ? 'on' : 'off' }}"
                    :ignoreWire="false" submitAction="toggleMaintenance" :confirmWithText="false"
                    :confirmWithPassword="false" :isErrorButton="! $isMaintenanceEnabled"
                    :disabled="$maintenanceBlockedReason !== null" :disabledTooltip="$maintenanceBlockedReason"
                    :title="$isMaintenanceEnabled ? 'Disable maintenance mode?' : 'Enable maintenance mode?'"
                    :buttonTitle="$isMaintenanceEnabled ? 'Disable maintenance' : 'Enable maintenance'"
                    :step2ButtonText="$isMaintenanceEnabled ? 'Disable maintenance' : 'Enable maintenance'"
                    :warningMessage="$isMaintenanceEnabled
                        ? 'Visitors can reach this application again right away.'
                        : 'Visitors cannot reach this application until you disable maintenance mode.'"
                    :actions="$isMaintenanceEnabled
                        ? ['All domains of this application serve the application again.']
                        : ['All domains of this application show the maintenance page with a 503 status.', 'The containers keep running.']" />
            </x-slot:actions>
        @endcan
        <div class="flex flex-col gap-4">
            @if ($maintenanceUnsupportedServers !== [])
                <x-callout type="warning" title="Upgrade Sentinel to use maintenance mode">
                    Maintenance mode needs Sentinel with ingress.maintenance.v1 on every server of the cluster. Upgrade
                    Sentinel on {{ implode(', ', $maintenanceUnsupportedServers) }}.
                </x-callout>
            @endif
            @if (! $workload->hasIngressRoutes())
                <x-callout type="info" title="Maintenance mode needs a domain">
                    The maintenance page shows on the domains of this application. Add a domain on the Domains page first.
                </x-callout>
            @endif
            @error('isMaintenanceEnabled')
                <p class="text-xs text-error">{{ $message }}</p>
            @enderror
            <x-forms.textarea canGate="update" :canResource="$workload" id="maintenancePage" rows="10" monospace
                label="Custom maintenance page (HTML)"
                placeholder="Leave empty to use the Coolify default maintenance page."
                helper="One self-contained HTML file (max {{ \App\Models\NodeWorkload::MAINTENANCE_PAGE_MAX_BYTES / 1024 }} KB) with inline CSS and images. Every server of the cluster keeps a copy for each domain, so the limit is smaller than on a single server." />
            @can('update', $workload)
                <div class="flex gap-2">
                    <x-forms.button type="button" wire:click="resetMaintenancePage">Reset to
                        default</x-forms.button>
                </div>
            @endcan
        </div>
    </x-application.settings-section>
</form>
