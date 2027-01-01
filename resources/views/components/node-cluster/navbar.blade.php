@props(['cluster'])

@teleport('#server-topbar-context')
    <div data-testid="node-cluster-topbar-context" class="flex min-w-0 items-center gap-1 text-[13px]">
        <span class="shrink-0 px-0.5 text-neutral-300 dark:text-fg-faint">/</span>
        <span class="min-w-0 truncate px-2 font-semibold text-black dark:text-fg">
            {{ $cluster->name }}
        </span>
        <x-experimental-icon class="shrink-0" />
        @if ($cluster->showsNetworkStatusBadge())
            <x-status-badge :status="$cluster->networkStatusLabel()" :type="$cluster->networkStatusBadgeType()" />
        @endif
    </div>
@endteleport

<div class="mb-3 w-full lg:hidden">
    <div class="flex min-w-0 flex-col gap-2">
        <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight! text-black dark:text-fg">
            {{ $cluster->name }}
        </h1>
        @if ($cluster->showsNetworkStatusBadge())
            <x-status-badge class="self-start" :status="$cluster->networkStatusLabel()"
                :type="$cluster->networkStatusBadgeType()" />
        @endif
    </div>
</div>
