<x-application.settings-section id="cluster-application-servers" title="Runs on"
    helper="The cluster that places this application, and the servers that run it.">
    @php($linkClass = 'font-medium text-black underline-offset-2 hover:underline dark:text-fg')
    <dl class="flex flex-col gap-2 text-sm">
        <div class="flex gap-4">
        <dt class="w-20 shrink-0 text-neutral-500 dark:text-fg-dim">Cluster</dt>
        <dd class="min-w-0 truncate">
            @if ($node?->cluster)
                <a href="{{ route('node-cluster.show', ['cluster_uuid' => $node->cluster->uuid]) }}" {{ wireNavigate() }}
                    class="{{ $linkClass }}">{{ $node->cluster->name }}</a>
            @else
                <span class="text-neutral-500 dark:text-fg-dim">None</span>
            @endif
        </dd>
        </div>
        <div class="flex gap-4">
        <dt class="w-20 shrink-0 text-neutral-500 dark:text-fg-dim">{{ $servers->count() > 1 ? 'Servers' : 'Server' }}</dt>
        <dd class="flex min-w-0 flex-col gap-1">
            @forelse ($servers as $server)
                @php($serverReplicaCount = $serverReplicas[$server->uuid] ?? 1)
                <div wire:key="cluster-application-server-{{ $server->uuid }}" class="min-w-0">
                    <div class="truncate">
                        <a href="{{ route('node.show', ['node_uuid' => $server->uuid]) }}" {{ wireNavigate() }}
                            class="{{ $linkClass }}">{{ $server->name }}</a>
                        @if ($serverReplicaCount > 1)
                            <span class="text-neutral-500 dark:text-fg-dim">· {{ $serverReplicaCount }} replicas</span>
                        @endif
                    </div>
                    @if (\App\Actions\Node\NotifyNodeReachability::isOffline($server))
                        <p class="text-xs text-error">{{ count($placements) > $serverReplicaCount ? 'Offline. The replicas on other servers keep serving.' : ($serverReplicaCount > 1 ? 'Offline. Change the replicas or the selection to run them on another server.' : 'Offline. Move the application to another server to recover it.') }}</p>
                    @endif
                </div>
            @empty
                <span class="text-neutral-500 dark:text-fg-dim">No server runs this application.</span>
            @endforelse
        </dd>
        </div>
    </dl>
</x-application.settings-section>

@if (! $workload->isDatabase() && ! $workload->isPreview())
    @php($replicasBlockedReason = $workload->replicas > 1 ? null : $workload->replicasBlockedReason())
    <x-application.settings-section id="cluster-application-replicas" title="Replicas"
        helper="Coolify spreads the replicas over the servers first: a server runs a second replica only when each allowed server runs one. Traffic goes to every healthy replica. To keep a visitor on one replica, turn on sticky sessions under Load balancer. A deploy updates one replica at a time. Store sessions and uploads outside the application before you use more than 1 replica.">
        <form wire:submit="saveReplicas" class="flex flex-col gap-4">
            @can('update', $workload)
                <x-unsaved-bar action="saveReplicas" targets="replicas,selectedServerUuids" />
            @endcan
            <div class="w-full sm:w-1/2">
                <x-forms.input id="replicas" type="number" min="1" max="{{ \App\Actions\Node\ScaleNodeWorkload::MAX_REPLICAS }}"
                    label="Replicas" canGate="update" :canResource="$workload" :disabled="$replicasBlockedReason !== null"
                    :helper="$workload->node_stack_id !== null
                        ? 'The deploy.replicas of the Compose file sets it. A value that you save here stays until the file changes deploy.replicas. A new replica goes to the server with the fewest replicas, the least loaded one on a tie.'
                        : 'A new replica goes to the server with the fewest replicas, the least loaded one on a tie, and deploys the current version without a build. A removed replica stops after its open requests end.'" />
            </div>
            @if ($replicaServerOptions !== [])
                @php($canUpdateReplicas = auth()->user()?->can('update', $workload) ?? false)
                <fieldset class="flex flex-col gap-3">
                    <div class="flex flex-col gap-1">
                        <legend class="text-sm font-medium text-black dark:text-fg">Servers for the replicas</legend>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">
                            @if ($selectedServerUuids === [])
                                No server selected: Coolify uses any server of the cluster.
                            @else
                                {{ count($selectedServerUuids) }} of {{ count($replicaServerOptions) }} selected: scaling and moves use only these servers.
                            @endif
                            One server can run more than one replica.
                        </p>
                    </div>
                    <div class="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
                        @foreach ($replicaServerOptions as $option)
                            @php($optionDisabled = ! $canUpdateReplicas || ($option['disabled'] && ! in_array($option['uuid'], $selectedServerUuids, true)))
                            <label wire:key="replica-server-{{ $option['uuid'] }}" for="replicaServer-{{ $option['uuid'] }}"
                                @class([
                                    'flex items-center gap-3 rounded-lg border border-neutral-200 bg-white p-3 transition-colors has-[:checked]:border-coollabs/40 has-[:checked]:bg-coollabs/[0.06] dark:border-white/[0.08] dark:bg-white/[0.03] dark:has-[:checked]:border-warning/40 dark:has-[:checked]:bg-warning/[0.07]',
                                    'cursor-pointer hover:bg-neutral-50 dark:hover:bg-white/[0.05]' => ! $optionDisabled,
                                    'cursor-not-allowed opacity-55' => $optionDisabled,
                                ])>
                                <input type="checkbox" id="replicaServer-{{ $option['uuid'] }}" wire:model="selectedServerUuids"
                                    value="{{ $option['uuid'] }}" @disabled($optionDisabled)
                                    class="size-4 shrink-0 rounded border-neutral-300 text-coollabs focus:ring-0 focus-visible:ring-2 focus-visible:ring-coollabs dark:border-white/20 dark:bg-transparent dark:text-warning dark:focus-visible:ring-warning">
                                <div
                                    class="flex size-8 shrink-0 items-center justify-center rounded-md bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                                    <x-reicon name="servers" class="size-4" />
                                </div>
                                <span class="min-w-0 grow">
                                    <span class="flex items-center gap-2">
                                        <strong class="truncate text-[13px] font-semibold text-black dark:text-fg">{{ $option['name'] }}</strong>
                                        @if ($option['offline'])
                                            <span class="shrink-0 text-[11px] font-medium text-error">Offline</span>
                                        @endif
                                    </span>
                                    <span class="block truncate text-xs text-neutral-500 dark:text-fg-dim">
                                        @if ($option['description'])
                                            {{ $option['description'] }}
                                        @else
                                            {{ $option['replicas'] === 0 ? 'No replica' : ($option['replicas'] === 1 ? '1 replica' : $option['replicas'].' replicas') }}
                                        @endif
                                    </span>
                                </span>
                            </label>
                        @endforeach
                    </div>
                    @error('selectedServerUuids')
                        <p class="text-xs text-error">{{ $message }}</p>
                    @enderror
                </fieldset>
            @endif
        </form>
        @php($stoppingReplicas = max(0, count($placements) - $workload->replicas))
        @if ($replicasBlockedReason !== null)
            <p class="mt-3 text-sm text-neutral-500 dark:text-fg-dim">{{ $replicasBlockedReason }}</p>
        @elseif ($deployingReplicas > 0 || $stoppingReplicas > 0)
            <div class="mt-3 flex items-center gap-2 text-sm text-neutral-600 dark:text-fg-dim" role="status">
                <x-loading compact />
                <span>
                    {{ collect([
                        $deployingReplicas > 0 ? ($deployingReplicas === 1 ? '1 replica is deploying' : $deployingReplicas.' replicas are deploying') : null,
                        $stoppingReplicas > 0 ? ($stoppingReplicas === 1 ? '1 replica is stopping' : $stoppingReplicas.' replicas are stopping') : null,
                    ])->filter()->implode('. ') }}.
                </span>
            </div>
        @elseif (count($placements) !== $workload->replicas)
            <p class="mt-3 text-sm text-warning">{{ count($placements) }} {{ count($placements) === 1 ? 'replica runs' : 'replicas run' }}, {{ $workload->replicas }} {{ $workload->replicas === 1 ? 'is' : 'are' }} set.
                @if (count($placements) < $workload->replicas)
                    No server can run another one now.
                @else
                    The extra replicas stop after the new ones run, usually within a minute.
                @endif
            </p>
        @endif
    </x-application.settings-section>

    <x-application.settings-section id="cluster-application-load-balancer" title="Load balancer"
        helper="How the ingress servers share the requests between the replicas. Ingress servers apply a change without a redeploy.">
        <form wire:submit="saveLoadBalancer" x-data class="flex flex-col gap-4">
            @can('update', $workload)
                <x-unsaved-bar action="saveLoadBalancer" targets="isStickySessionEnabled,stickySessionCookieName,stickySessionMaxAge" />
            @endcan
            @if ($stickySessionUnsupportedServers !== [])
                <x-callout type="warning" title="Upgrade Sentinel to use sticky sessions">
                    Sticky sessions need Sentinel with ingress.sticky_sessions.v1 on every server of the cluster. Upgrade
                    Sentinel on {{ implode(', ', $stickySessionUnsupportedServers) }}. Until then, ingress sends the requests
                    to the replicas in turn.
                </x-callout>
            @else
                <x-callout type="info" title="Load balancer needs replicas" x-show="Number($wire.replicas) < 2">
                    Set more than one replica to keep each visitor on one replica.
                </x-callout>
            @endif
            <fieldset @if ($stickySessionUnsupportedServers === []) x-bind:disabled="Number($wire.replicas) < 2" @else disabled @endif
                class="flex min-w-0 flex-col gap-4">
                <div class="grid gap-4 lg:grid-cols-2">
                    <x-forms.listbox id="isStickySessionEnabled" label="Sticky sessions"
                        helper="Ingress sets a cookie, so that the requests of one visitor go to the same replica. Use it when a replica keeps sessions, uploads, or WebSocket state in its memory. When the replica of a visitor stops, the visitor goes to another one."
                        :disabled="$stickySessionUnsupportedServers !== []" canGate="update" :canResource="$workload"
                        :options="[
                            ['value' => false, 'label' => 'Disabled', 'description' => 'Each request goes to the next replica'],
                            ['value' => true, 'label' => 'Enabled', 'description' => 'A cookie keeps a visitor on one replica'],
                        ]" />
                </div>
                <div x-show="$wire.isStickySessionEnabled" class="grid gap-4 lg:grid-cols-2">
                    <x-forms.input id="stickySessionCookieName" label="Cookie name" placeholder="Generated when you save"
                        helper="Lowercase letters, digits, - and _, starting with a letter. Empty generates a random name."
                        canGate="update" :canResource="$workload" />
                    <x-forms.input id="stickySessionMaxAge" type="number" min="{{ \App\Models\Application::MIN_STICKY_SESSION_MAX_AGE }}"
                        max="{{ \App\Models\Application::MAX_STICKY_SESSION_MAX_AGE }}" label="Max age (seconds)"
                        placeholder="Until the browser closes"
                        helper="How long the browser keeps the cookie. Empty keeps it until the browser closes."
                        canGate="update" :canResource="$workload" />
                </div>
            </fieldset>
        </form>
    </x-application.settings-section>
@endif

@if (\App\Actions\Node\FailOverNode::ENABLED)
@if ($workload->isDatabase())
    <x-application.settings-section id="cluster-application-failover" title="Failover"
        helper="What Coolify does when the server of this database goes offline.">
        <p class="text-sm text-neutral-500 dark:text-fg-dim">Coolify does not move a database away from an offline server, because
            its data is on that server. When the server goes offline, you get a notification. The database runs again when the
            server comes back.</p>
    </x-application.settings-section>
@elseif ($workload->node_stack_id !== null)
    <x-application.settings-section id="cluster-application-failover" title="Failover"
        helper="What Coolify does when the server of this service goes offline.">
        <p class="text-sm text-neutral-500 dark:text-fg-dim">This service uses the Failover setting of its stack.</p>
    </x-application.settings-section>
@elseif (! $workload->isPreview())
    <x-application.settings-section id="cluster-application-failover" title="Failover"
        helper="What Coolify does when the server of this application goes offline.">
        <div class="flex flex-col gap-3">
            <div class="w-full sm:w-1/2">
                <x-forms.listbox id="isFailoverEnabled" label="Automatic failover" onChange="saveFailover"
                    canGate="update" :canResource="$workload"
                    helper="When the server stays offline for the failover delay of the cluster and no other server reaches it, Coolify moves this application to another server. Choose Manual for a worker that must never run two times, such as a queue consumer or a bot with one connection: if only the connection to Coolify is down, the old copy can still run until the server comes back."
                    :options="[
                        ['value' => true, 'label' => 'Automatic'],
                        ['value' => false, 'label' => 'Manual'],
                    ]" />
            </div>
            @if ($workload->hasVolumesWithData())
                <p class="text-sm text-warning">This application has volume data, so Coolify does not move it away from an offline
                    server. It runs again when the server comes back.</p>
            @endif
        </div>
    </x-application.settings-section>
@endif
@endif
