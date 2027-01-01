{{-- The v4 service log page: one block for each container, collapsed when there are several. A server with more than one replica of a service names each with #n. --}}
<div class="flex w-full flex-col gap-4">
    @php($blocks = collect($services)->flatMap(fn (array $service): array => collect($service['placements'])->map(fn (array $placement): array => ['service' => $service, 'placement' => $placement])->all()))
    @forelse ($blocks as $block)
        @php($blockWorkload = $workloads->firstWhere('uuid', $block['service']['uuid']))
        <livewire:project.shared.get-logs wire:key="cluster-stack-logs-{{ $block['service']['uuid'] }}-{{ $block['placement']['node']->uuid }}-{{ $block['placement']['instance'] }}"
            :server="$block['placement']['node']" :resource="$blockWorkload" :instance="$block['placement']['instance']"
            :container="$blockWorkload->containerNameOn($block['placement']['node'], $block['placement']['instance'])"
            :displayName="$block['service']['service'].($blocks->count() > count($services) ? ' ('.$block['placement']['label'].')' : '')"
            :expandByDefault="$blocks->count() === 1" />
    @empty
        <x-empty size="lg" title="Runtime logs unavailable"
            description="No service of this stack is placed on a server, so there are no runtime logs to show."
            icon-name="file-content" />
    @endforelse
</div>
