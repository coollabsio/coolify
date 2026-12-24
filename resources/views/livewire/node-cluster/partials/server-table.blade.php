{{-- Cluster server rows on the Servers page. Expects $nodes, $cluster (nullable), and $sentinelRelease. --}}
@php
    // Below sm the table fits the screen without the Sentinel column, so the name stays visible.
    $serverGridClasses = 'grid grid-cols-[minmax(0,1fr)_5.5rem_6.5rem] gap-3 px-4 sm:min-w-[620px] sm:grid-cols-[minmax(0,1fr)_6.5rem_10rem_9.5rem]';
@endphp
<div class="overflow-x-auto">
    <div
        class="{{ $serverGridClasses }} border-b border-neutral-200 bg-neutral-50 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
        <div>Server</div>
        <div>Ingress</div>
        <div class="hidden sm:block">Sentinel</div>
        <div>Status</div>
    </div>
    @foreach ($nodes as $node)
        @php
            $serverStatus = $node->statusBadge();
            $ingressBadge = \App\Models\NodeCluster::ingressBadge($cluster ? $cluster->nodeIngressState($node) : ($node->is_ingress ? 'on' : 'off'));
            $sentinelVersion = $node->runningSentinelVersion();
        @endphp
        <a wire:key="cluster-server-{{ $node->uuid }}" href="{{ route('node.show', ['node_uuid' => $node->uuid]) }}"
            {{ wireNavigate() }}
            class="{{ $serverGridClasses }} min-h-14 items-center border-b border-neutral-200 py-2.5 text-[12px] transition-colors last:border-b-0 hover:bg-neutral-50 hover:no-underline dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
            <div class="flex min-w-0 items-center gap-3">
                {{-- Below sm, the icon and the architecture give their room to the name. --}}
                <div
                    class="hidden size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 sm:flex dark:border-white/[0.1] dark:bg-white/[0.035] dark:text-fg-dim">
                    <x-reicon name="servers" class="size-4" />
                </div>
                <div class="min-w-0">
                    <div class="flex min-w-0 items-center gap-1.5">
                        <p class="truncate text-[13px] font-semibold text-black dark:text-fg" title="{{ $node->name }}">{{ $node->name }}</p>
                        <span class="hidden sm:inline-flex"><x-node.architecture :node="$node" /></span>
                    </div>
                    <p class="truncate text-[11px] text-neutral-500 dark:text-fg-faint">{{ $node->description }}</p>
                </div>
            </div>
            <div>
                <x-status-badge :status="$ingressBadge['status']" :type="$ingressBadge['type']" />
            </div>
            <div class="hidden min-w-0 flex-col items-start gap-1 sm:flex">
                <span class="truncate font-mono text-[11px] text-neutral-600 dark:text-fg-dim">{{ $sentinelVersion ?? '-' }}</span>
                @if ($node->needsSentinelUpgrade($sentinelRelease))
                    <x-status-badge status="Upgrade available" type="warning" />
                @endif
            </div>
            <div>
                <x-status-badge :status="$serverStatus['status']" :type="$serverStatus['type']" />
            </div>
        </a>
    @endforeach
</div>
