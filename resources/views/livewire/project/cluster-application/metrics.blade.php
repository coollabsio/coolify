<div class="flex flex-col gap-6" @if ($node?->isMetricsEnabled()) x-init="$wire.loadData()" @endif>
    @if ($node === null)
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect CPU and memory usage of this resource on each of its servers.">
            <x-empty size="sm" title="Not on a server yet"
                description="Deploy this resource to a server to begin collecting CPU and memory metrics."
                icon-name="dashboard" />
        </x-application.settings-section>
    @elseif (! $node->isMetricsEnabled())
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect CPU and memory usage of this resource on each of its servers.">
            <x-slot:actions>
                <a class="button" href="{{ route('node.metrics', ['node_uuid' => $node->uuid]) }}" {{ wireNavigate() }}>
                    Server metrics
                    <x-external-link />
                </a>
            </x-slot:actions>
            @if ($nodes->count() > 1)
                <div class="mb-4 max-w-xs">
                    <x-forms.listbox id="nodeUuid" label="Server" live :options="$nodes->map(fn ($option) => ['value' => $option->uuid, 'label' => $option->name])->all()" />
                </div>
            @endif
            <x-empty size="sm" title="Metrics are not enabled"
                description="Enable metrics for this server before collecting usage data of this resource."
                icon-name="dashboard" />
        </x-application.settings-section>
    @else
        @if ($this->pollSeconds())
            <div wire:key="metrics-poll-{{ $this->pollSeconds() }}" wire:poll.{{ $this->pollSeconds() }}s="pollData" class="hidden"></div>
        @endif
        <x-application.settings-section id="metrics-overview-section" title="Metrics"
            helper="Inspect recent CPU and memory usage reported by Sentinel. During a deploy, the old and the new container both report usage.">
            <x-slot:actions>
                <x-live-toggle :active="$live" storageKey="resource-metrics-live" />
            </x-slot:actions>
            <div class="grid max-w-2xl gap-4 sm:grid-cols-2">
                @if ($nodes->count() > 1)
                    <x-forms.listbox id="nodeUuid" label="Server" live :options="$nodes->map(fn ($option) => ['value' => $option->uuid, 'label' => $option->name])->all()" />
                @endif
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
