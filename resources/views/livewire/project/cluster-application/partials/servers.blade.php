<x-application.settings-section id="cluster-application-cluster" title="Cluster"
    helper="The cluster that places this application on its servers.">
    <div class="flex flex-col gap-4 sm:flex-row sm:items-center sm:justify-between">
        <div class="flex min-w-0 items-center gap-3">
            <div
                class="flex size-10 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                <x-reicon name="destinations" class="size-5" />
            </div>
            <h4 class="truncate text-sm font-semibold text-black dark:text-fg">{{ $node?->cluster?->name ?? 'None' }}</h4>
        </div>
        @if ($node?->cluster)
            <a href="{{ route('node-cluster.show', ['cluster_uuid' => $node->cluster->uuid]) }}" {{ wireNavigate() }}
                class="button shrink-0">Open cluster</a>
        @endif
    </div>
</x-application.settings-section>

<x-application.settings-section id="cluster-application-servers" :title="$servers->count() > 1 ? 'Servers' : 'Server'"
    helper="The servers that run this application.">
    <div class="flex flex-col divide-y divide-neutral-200 dark:divide-white/[0.07]">
        @forelse ($servers as $server)
            <div wire:key="cluster-application-server-{{ $server->uuid }}"
                class="flex flex-col gap-4 py-3 first:pt-0 last:pb-0 sm:flex-row sm:items-center sm:justify-between">
                <div class="flex min-w-0 items-center gap-3">
                    <div
                        class="flex size-10 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                        <x-reicon name="servers" class="size-5" />
                    </div>
                    <div class="min-w-0">
                        @php($serverReplicaCount = $serverReplicas[$server->uuid] ?? 1)
                        <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                            {{ $server->name }}
                            @if ($serverReplicaCount > 1)
                                <span class="font-normal text-neutral-500 dark:text-fg-dim">· {{ $serverReplicaCount }} replicas</span>
                            @endif
                        </h4>
                        @if (\App\Actions\Node\NotifyNodeReachability::isOffline($server))
                            <p class="mt-1 text-xs text-error">{{ count($placements) > $serverReplicaCount ? 'Offline. The replicas on other servers keep serving.' : ($serverReplicaCount > 1 ? 'Offline. Change the replicas or the selection to run them on another server.' : 'Offline. Move the application to another server to recover it.') }}</p>
                        @endif
                        @if ($server->ip)
                            <p class="mt-1 font-mono text-xs text-neutral-500 dark:text-fg-dim">{{ $server->ip }}</p>
                        @endif
                    </div>
                </div>
                <a href="{{ route('node.show', ['node_uuid' => $server->uuid]) }}" {{ wireNavigate() }}
                    class="button shrink-0">Open server</a>
            </div>
        @empty
            <p class="text-sm text-neutral-500 dark:text-fg-dim">No server runs this application.</p>
        @endforelse
    </div>
</x-application.settings-section>

@if (! $workload->isDatabase() && ! $workload->isPreview())
    @php($replicasBlockedReason = $workload->replicas > 1 ? null : $workload->replicasBlockedReason())
    <x-application.settings-section id="cluster-application-replicas" title="Replicas"
        helper="Coolify spreads the replicas over the servers first: a server runs a second replica only when each allowed server runs one. Traffic goes to every healthy replica, without sticky sessions. A deploy updates one replica at a time. Store sessions and uploads outside the application before you use more than 1 replica.">
        <form wire:submit="saveReplicas" class="flex flex-col gap-4">
            <div class="w-full sm:w-1/2">
                <x-forms.input id="replicas" type="number" min="1" max="{{ \App\Actions\Node\ScaleNodeWorkload::MAX_REPLICAS }}"
                    label="Replicas" canGate="update" :canResource="$workload" :disabled="$replicasBlockedReason !== null"
                    :helper="$workload->node_stack_id !== null
                        ? 'The deploy.replicas of the Compose file sets it. A value that you save here stays until the file changes deploy.replicas. A new replica goes to the server with the fewest replicas, the least loaded one on a tie.'
                        : 'A new replica goes to the server with the fewest replicas, the least loaded one on a tie, and deploys the current version without a build. A removed replica stops after its open requests end.'" />
            </div>
            @if ($replicaServerOptions !== [])
                <div class="flex flex-col gap-1">
                    <p class="text-sm font-medium text-black dark:text-fg">Servers for the replicas</p>
                    <p class="text-xs text-neutral-500 dark:text-fg-dim">Select none to let Coolify use any server of the cluster.
                        With a selection, scaling, moves, and automatic failover use only the selected servers. One server can run more than one replica.</p>
                    <div class="grid gap-1 sm:grid-cols-2">
                        @foreach ($replicaServerOptions as $option)
                            <x-forms.checkbox wire:key="replica-server-{{ $option['uuid'] }}" id="replicaServer-{{ $option['uuid'] }}"
                                wire:model="selectedServerUuids" :domValue="$option['uuid']" :label="$option['name']"
                                :helper="$option['description']"
                                :disabled="$option['disabled'] && ! in_array($option['uuid'], $selectedServerUuids, true)" />
                        @endforeach
                    </div>
                    @error('selectedServerUuids')
                        <p class="text-xs text-error">{{ $message }}</p>
                    @enderror
                </div>
            @endif
            @can('update', $workload)
                <div>
                    <x-forms.button type="submit">Save</x-forms.button>
                </div>
            @endcan
        </form>
        @if ($replicasBlockedReason !== null)
            <p class="mt-3 text-sm text-neutral-500 dark:text-fg-dim">{{ $replicasBlockedReason }}</p>
        @elseif (count($placements) !== $workload->replicas)
            <p class="mt-3 text-sm text-warning">{{ count($placements) }} {{ count($placements) === 1 ? 'replica runs' : 'replicas run' }}, {{ $workload->replicas }} {{ $workload->replicas === 1 ? 'is' : 'are' }} set.
                @if (count($placements) < $workload->replicas)
                    No server can run another one now.
                @endif
            </p>
        @endif
    </x-application.settings-section>
@endif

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
