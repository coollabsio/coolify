{{-- Reuses the v4 runtime log viewer: one block per replica, expanded when there is only one. A server with more than one replica names each with #n. --}}
<div class="flex w-full flex-col gap-4">
    @forelse ($placements as $placement)
        @if (count($placements) > 1)
            <div wire:key="cluster-application-logs-label-{{ $placement['node']->uuid }}-{{ $placement['instance'] }}" class="flex items-center gap-2 px-1">
                <x-reicon name="servers" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">{{ $placement['label'] }}</p>
            </div>
        @endif
        <livewire:project.shared.get-logs wire:key="cluster-application-logs-{{ $placement['node']->uuid }}-{{ $placement['instance'] }}"
            :server="$placement['node']" :resource="$workload" :instance="$placement['instance']"
            :container="$workload->containerNameOn($placement['node'], $placement['instance'])"
            :displayName="$workload->name" :expandByDefault="count($placements) === 1" />
    @empty
        <x-empty size="lg" title="Runtime logs unavailable"
            description="This application is not placed on a server, so there are no runtime logs to show."
            icon-name="file-content" />
    @endforelse
</div>
