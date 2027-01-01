<x-application.settings-section id="node-overview-section" title="Server overview"
    helper="Connection details and host information that Sentinel reports.">
    @can('manageSentinel', $node)
        <x-slot:actions>
            <x-forms.button type="button" wire:click="validateNode" :isHighlighted="! $node->is_usable"
                title="Check Podman and the host requirements, then update the server status">
                <x-reicon :name="$node->is_usable ? 'refresh' : 'alert-circle'" class="size-3.5" />
                {{ $node->is_usable ? 'Revalidate connection' : 'Validate connection' }}
            </x-forms.button>
            <x-forms.button type="button" wire:click="refreshInformation"
                title="Refresh server information">
                <x-reicon name="refresh" class="size-3.5" />
                Refresh details
            </x-forms.button>
        </x-slot:actions>
    @endcan

    @if (! $node->is_usable && filled($node->validation_logs))
        <x-callout type="warning" title="Server is not ready" class="mb-4">
            {{ $node->validation_logs }}
        </x-callout>
    @endif

    @if (data_get($node->metadata, 'runtime_events') === 'unavailable')
        <x-callout type="warning" title="Crash detection is slow" class="mb-4">
            Podman events are not available. Sentinel sees a stopped or crashed container only at its check of each 15 seconds. The Sentinel log on the server shows the reason.
        </x-callout>
    @endif

    <div class="flex items-start gap-3">
        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-600 dark:bg-white/[0.06] dark:text-fg-dim">
            <x-reicon name="servers" class="size-4.5" />
        </div>
        <div>
            <p class="text-sm font-medium text-neutral-950 dark:text-fg">{{ $node->name }}</p>
            <p class="mt-1 text-xs leading-5 text-neutral-500 dark:text-fg-dim">
                {{ $node->is_usable ? 'The server is reachable, validated, and ready to host resources.' : 'Validate the connection before using this server.' }}
            </p>
        </div>
    </div>

    <dl class="mt-4 grid gap-x-6 gap-y-5 border-t border-neutral-200 pt-4 sm:grid-cols-2 lg:grid-cols-3 dark:border-white/[0.08]">
        @foreach ($overviewDetails as $detailLabel => $detailValue)
            <div class="min-w-0">
                <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{{ $detailLabel }}</dt>
                <dd class="mt-1 flex min-w-0 items-center gap-1.5 text-sm font-medium text-neutral-950 dark:text-fg">
                    <span class="truncate">{{ $detailValue }}</span>
                </dd>
            </div>
        @endforeach
        <div>
            <dt class="text-xs font-medium text-neutral-500 dark:text-fg-dim">Cluster</dt>
            <dd class="mt-1 text-sm font-medium text-neutral-950 dark:text-fg">
                @if ($node->cluster)
                    <a href="{{ route('node-cluster.show', ['cluster_uuid' => $node->cluster->uuid]) }}" {{ wireNavigate() }}>
                        {{ $node->cluster->name }}
                    </a>
                @else
                    <span class="text-neutral-500 dark:text-fg-dim">Not assigned</span>
                @endif
            </dd>
        </div>
    </dl>
</x-application.settings-section>

<form wire:submit="saveConnection" class="application-settings-form">
<x-unsaved-bar action="saveConnection" targets="connection" />
<x-application.settings-section id="node-connection-section" title="Connection"
    helper="How Coolify identifies and connects to this server.">
    <div class="grid gap-4 sm:grid-cols-2">
        <x-forms.input id="connection.name" label="Name" canGate="update" :canResource="$node" required />
        <x-forms.input id="connection.description" label="Description" canGate="update" :canResource="$node" />
    </div>
    <div class="mt-4 grid gap-4 lg:grid-cols-3">
        <x-forms.input id="connection.ip" label="IP address or domain" type="password" canGate="update" :canResource="$node" required />
        <x-forms.input id="connection.user" label="SSH user" canGate="update" :canResource="$node" required />
        <x-forms.input id="connection.port" label="SSH port" type="number" min="1" max="65535" canGate="update" :canResource="$node" required />
    </div>
    @if (filled($node->wireguard_ip))
        <div class="mt-4 grid gap-4 lg:grid-cols-3">
            <x-forms.input id="node-connection-private-ip" label="Private IP" type="password" :value="$node->wireguard_ip" readonly />
        </div>
    @endif
    <div class="mt-4 grid gap-4 lg:grid-cols-3">
        <x-forms.input id="connection.settings.connection_timeout" label="Connection timeout" type="number" min="1" max="300" required
            helper="Seconds to wait before an SSH connection fails." canGate="update" :canResource="$node" />
        <x-forms.listbox id="connection.settings.server_timezone" label="Server timezone" searchable
            :options="collect(timezone_identifiers_list())->map(fn ($timezone) => ['value' => $timezone, 'label' => $timezone])->all()"
            canGate="update" :canResource="$node" />
        <x-forms.input id="connection.settings.wildcard_domain" label="Wildcard domain" placeholder="https://example.com"
            helper="New resources can receive generated subdomains from this domain." canGate="update" :canResource="$node" />
    </div>
</x-application.settings-section>
</form>

<form wire:submit="saveImageCleanup" class="application-settings-form">
<x-unsaved-bar action="saveImageCleanup" targets="imageCleanup" />
<x-application.settings-section id="node-image-cleanup-section" title="Image cleanup"
    helper="Removes the images that no container uses. The deployed revision and the 2 revisions before it of each application, the last 3 builds of each application on a builder server, and the builder, BuildKit, and Sentinel images stay. Volumes, networks, and the build cache stay.">
    @can('update', $node)
        <x-slot:actions>
            <x-forms.button type="button" wire:click="cleanupImages" title="Clean up images now">
                Clean up now
            </x-forms.button>
        </x-slot:actions>
    @endcan
    <div class="grid gap-4 sm:grid-cols-2">
        <x-forms.input id="imageCleanup.frequency" label="Frequency" placeholder="0 0 * * *" required
            helper="A cron expression in the timezone of the server. The default is every day at 00:00." canGate="update" :canResource="$node" />
        <x-forms.input id="imageCleanup.threshold" label="Disk threshold (%)" type="number" min="1" max="100" required
            helper="A cleanup also starts when the disk use of the server is at or above this value." canGate="update" :canResource="$node" />
    </div>
    @isset($lastImageCleanup)
        <p class="mt-4 text-sm text-neutral-500 dark:text-fg-dim">{{ $lastImageCleanup }}</p>
    @endisset
</x-application.settings-section>
</form>

<form wire:submit="saveBuildLimits" class="application-settings-form">
<x-unsaved-bar action="saveBuildLimits" targets="buildLimits" />
<x-application.settings-section id="node-builds-section" title="Builds"
    helper="The builds that this server runs at the same time, and the limits of BuildKit. All builds of the server share BuildKit. Other builds of the cluster wait in a queue of at most 50 builds. Only a team admin can change these settings.">
    @can('update', $node)
        <x-slot:actions>
            <x-forms.button type="submit">Save</x-forms.button>
        </x-slot:actions>
    @endcan
    <div class="grid gap-4 sm:grid-cols-2">
        <x-forms.input id="buildLimits.concurrent_builds" label="Concurrent builds" type="number" min="1" max="16" required
            helper="1 to 16. The default is 1. Each build uses memory and CPU of the server, and a queue worker of Coolify while it runs." canGate="update" :canResource="$node" />
        <x-forms.input id="buildLimits.memory_limit_gb" label="BuildKit memory limit (GB)" type="number" step="0.25" min="0.25"
            placeholder="50% of the server memory" helper="Empty: 50% of the memory of the server. At the limit, the kernel stops BuildKit, and the running builds of this server fail." canGate="update" :canResource="$node" />
        <x-forms.input id="buildLimits.cpu_limit" label="BuildKit CPU limit" type="number" step="0.1" min="0.1"
            placeholder="No limit" helper="Empty: no limit. BuildKit always has half of the CPU weight of a workload, so workloads get priority when the server is busy." canGate="update" :canResource="$node" />
        <x-forms.input id="buildLimits.cache_gb" label="Build cache (GB)" type="number" min="1"
            placeholder="20% of the root disk" helper="Empty: 20% of the root disk. BuildKit removes old cache above this size, and keeps 10% of the disk free." canGate="update" :canResource="$node" />
    </div>
    <div class="mt-4 space-y-1 text-sm text-neutral-500 dark:text-fg-dim">
        @if ($node->supportsCapability(\App\Models\NodeBuild::CONCURRENT_CAPABILITY) !== true)
            <p>Sentinel on this server is too old for concurrent builds and BuildKit limits. It runs 1 build at a time. Upgrade Sentinel to use these settings.</p>
        @else
            @if (filled(data_get($node->metadata, 'builder_memory_limit_bytes')))
                <p>BuildKit memory limit now: {{ formatBytes((int) data_get($node->metadata, 'builder_memory_limit_bytes')) }}.</p>
            @endif
            @if (data_get($node->metadata, 'builder_replace_pending') === true)
                <p>New BuildKit limits wait until the running builds of this server end. No new build starts here until then.</p>
            @endif
        @endif
        @if ($manyBuildSlots ?? false)
            <p class="text-amber-700 dark:text-warning">The servers of this Coolify instance allow 3 or more concurrent builds. Each running build holds a queue worker. A self-hosted Coolify has 4 queue workers by default (HORIZON_MAX_PROCESSES), so many builds can delay deploys and other jobs.</p>
        @endif
    </div>
</x-application.settings-section>
</form>

<form wire:submit="saveGpu" class="application-settings-form">
<x-application.settings-section id="node-gpu-section" title="GPU"
    helper="NVIDIA GPUs for cluster applications, through the CDI spec of the NVIDIA Container Toolkit. Coolify does not install the driver or the toolkit.">
    @can('update', $node)
        <x-slot:actions>
            <x-forms.button type="submit">Save</x-forms.button>
        </x-slot:actions>
    @endcan
    <x-forms.checkbox id="gpuEnabled" label="Allow GPU workloads" canGate="update" :canResource="$node"
        helper="Only a team admin can change this. A GPU gives a container device files and driver files of the server. Applications that ask for a GPU deploy only on servers that allow it." />
    @php
        $gpuCheck = data_get($node->metadata, 'gpu_cdi_check');
        $gpuDevices = (array) data_get($node->metadata, 'gpu_cdi_devices', []);
    @endphp
    <div class="mt-4 text-sm text-neutral-500 dark:text-fg-dim">
        @if ($gpuCheck === null)
            Sentinel on this server does not report GPUs yet. Upgrade Sentinel to see the CDI check.
        @else
            <p>CDI check: {{ $gpuCheck }}</p>
            @if ($gpuDevices !== [])
                <p class="mt-1 font-mono">{{ implode(', ', $gpuDevices) }}</p>
            @endif
        @endif
        <p class="mt-1">To use a GPU, install the NVIDIA driver and the NVIDIA Container Toolkit, then run
            <code>nvidia-ctk cdi generate --output=/etc/cdi/nvidia.yaml</code>. See the
            <a class="underline" href="https://docs.nvidia.com/datacenter/cloud-native/container-toolkit/latest/cdi-support.html" target="_blank" rel="noopener">NVIDIA CDI documentation</a>.</p>
    </div>
</x-application.settings-section>
</form>
