<div class="flex flex-col gap-6"
    @if (
        $resource->getMorphClass() !== 'App\Models\Application' ||
            ($resource->build_pack !== 'dockercompose' &&
                $resource->destination->server->isMetricsEnabled() &&
                str($resource->status)->contains('running'))) x-init="$wire.loadData()"
    @endif>
    @if ($resource->getMorphClass() === 'App\Models\Application' && $resource->build_pack === 'dockercompose')
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect CPU and memory usage for this application.">
            <x-empty size="sm" title="Metrics unavailable"
                description="Container metrics are not currently available for Docker Compose applications."
                icon-name="dashboard" />
        </x-application.settings-section>
    @elseif (!$resource->destination->server->isMetricsEnabled())
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect CPU and memory usage for this application.">
            <x-slot:actions>
                <a class="button"
                    href="{{ route('server.metrics', ['server_uuid' => $resource->destination->server->uuid]) }}"
                    {{ wireNavigate() }}>
                    Server metrics
                    <x-external-link />
                </a>
            </x-slot:actions>
            <x-empty size="sm" title="Metrics are not enabled"
                description="Enable metrics for this server before collecting application usage data."
                icon-name="dashboard" />
        </x-application.settings-section>
    @elseif (!str($resource->status)->contains('running'))
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect CPU and memory usage for this application.">
            <x-slot:actions>
                <x-status-badge status="Not running" type="neutral" />
            </x-slot:actions>
            <x-empty size="sm" title="Container is not running"
                description="Start the application to begin collecting CPU and memory metrics."
                icon-name="dashboard" />
        </x-application.settings-section>
    @else
        @if ($this->pollSeconds())
            <div wire:key="metrics-poll-{{ $this->pollSeconds() }}" wire:poll.{{ $this->pollSeconds() }}s="pollData" class="hidden"></div>
        @endif
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect recent CPU and memory usage reported by Sentinel.">
            <x-slot:actions>
                <x-live-toggle :active="$live" storageKey="resource-metrics-live" />
            </x-slot:actions>
            <div class="max-w-xs">
                <x-forms.listbox id="interval" label="Time range" onChange="setInterval" :options="[
                    ['value' => 5, 'label' => 'Last 5 minutes'],
                    ['value' => 10, 'label' => 'Last 10 minutes'],
                    ['value' => 30, 'label' => 'Last 30 minutes'],
                    ['value' => 60, 'label' => 'Last hour'],
                    ['value' => 720, 'label' => 'Last 12 hours'],
                    ['value' => 10080, 'label' => 'Last week'],
                    ['value' => 43200, 'label' => 'Last 30 days'],
                ]" />
            </div>
            <p class="mt-3 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                Ranges up to one hour refresh live every five seconds. Longer ranges load once; turn on live refresh to update them every minute.
            </p>
        </x-application.settings-section>

        @include('livewire.project.shared.partials.metrics-charts')
    @endif
</div>
