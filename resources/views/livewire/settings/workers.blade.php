<div wire:poll.5s>
    <x-slot:title>
        Workers | Coolify
    </x-slot>

    @php
        $nodeGrid = 'grid-cols-[minmax(12rem,1fr)_7rem_6rem_6rem_12rem_7rem_9rem]';
        $jobGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_5rem_7rem_minmax(12rem,1fr)]';
        $queueGrid = 'grid-cols-[minmax(10rem,1fr)_6rem_6rem_6rem]';
        $row = 'data-table-row border-b border-neutral-200 text-[13px] text-neutral-700 last:border-b-0 dark:border-white/[0.07] dark:text-fg-dim';
        $strong = 'min-w-0 truncate font-medium text-neutral-950 dark:text-fg';
        $states = ['running' => ['Running', 'success'], 'paused' => ['Paused', 'warning'], 'stopping' => ['Stopping', 'warning']];
        $hasJobs = collect($nodes)->contains(fn (array $node): bool => $node['jobs'] !== []);
    @endphp

    <x-settings.layout>
        <div class="application-settings-form flex min-w-0 flex-col gap-6">
            <x-application.settings-section title="Workers" :flush="$nodes !== []"
                helper="Each Go worker process of this Coolify instance. Horizon runs the jobs that no Go worker runs.">
                <x-slot:actions>
                    <x-experimental-badge />
                </x-slot:actions>
                @if ($nodes === [])
                    <x-empty size="sm" title="No Go worker is active" description="Horizon runs all jobs."
                        icon-name="servers" />
                @else
                    <div class="overflow-x-auto">
                        <div class="data-table min-w-[68rem]">
                            <div class="data-table-header {{ $nodeGrid }}">
                                <span>Host</span>
                                <span>Version</span>
                                <span>State</span>
                                <span>Scheduler</span>
                                <span>Started</span>
                                <span>Last report</span>
                                <span>Busy slots</span>
                            </div>
                            @foreach ($nodes as $node)
                                <div wire:key="worker-node-{{ $node['id'] }}" class="{{ $row }} {{ $nodeGrid }}">
                                    <span class="{{ $strong }}" title="{{ $node['host'] }}">{{ $node['host'] }}</span>
                                    <span class="min-w-0 truncate" title="{{ $node['version'] }}">{{ $node['version'] }}</span>
                                    <span><x-status-badge :status="$states[$node['state']][0] ?? $node['state']"
                                            :type="$states[$node['state']][1] ?? 'neutral'" /></span>
                                    <span>{{ $node['scheduler'] ? 'Yes' : 'No' }}</span>
                                    <span class="tabular-nums">{{ gmdate('Y-m-d H:i:s', $node['started_at']) }} UTC</span>
                                    <span class="tabular-nums">{{ $this->formatDuration(now()->timestamp - $node['seen_at']) }} ago</span>
                                    <span class="flex min-w-0 flex-col">
                                        @foreach ($node['pools'] as $pool)
                                            <span class="truncate tabular-nums" title="{{ implode(', ', $pool['queues'] ?? []) }}">{{ $pool['name'] }}: {{ $pool['busy'] }} / {{ $pool['slots'] }}</span>
                                        @endforeach
                                    </span>
                                </div>
                            @endforeach
                        </div>
                    </div>
                @endif
            </x-application.settings-section>

            @if ($nodes !== [])
                <x-application.settings-section title="Running jobs" :flush="$hasJobs">
                    @if (! $hasJobs)
                        <x-empty size="sm" title="No running jobs" description="No Go worker runs a job now." />
                    @else
                        <div class="overflow-x-auto">
                            <div class="data-table min-w-[52rem]">
                                <div class="data-table-header {{ $jobGrid }}">
                                    <span>Job</span>
                                    <span>Queue</span>
                                    <span>Attempt</span>
                                    <span>Running for</span>
                                    <span>Host</span>
                                </div>
                                @foreach ($nodes as $node)
                                    @foreach ($node['jobs'] as $job)
                                        <div wire:key="worker-job-{{ $node['id'] }}-{{ $job['id'] }}" class="{{ $row }} {{ $jobGrid }}">
                                            <span class="{{ $strong }}" title="{{ $job['class'] }}">{{ class_basename($job['class']) }}</span>
                                            <span>{{ $job['queue'] }}</span>
                                            <span class="tabular-nums">{{ $job['attempt'] }}</span>
                                            {{-- Both times are from the clock of the node. --}}
                                            <span class="tabular-nums">{{ $this->formatDuration($node['seen_at'] - $job['started_at']) }}</span>
                                            <span class="min-w-0 truncate" title="{{ $node['host'] }}">{{ $node['host'] }}</span>
                                        </div>
                                    @endforeach
                                @endforeach
                            </div>
                        </div>
                    @endif
                </x-application.settings-section>
            @endif

            <x-application.settings-section title="Queues" flush
                helper="The jobs that wait for a Go worker. The queues of Horizon are not in this list.">
                <div class="overflow-x-auto">
                    <div class="data-table min-w-[34rem]">
                        <div class="data-table-header {{ $queueGrid }}">
                            <span>Queue</span>
                            <span class="text-right">Waiting</span>
                            <span class="text-right">Delayed</span>
                            <span class="text-right">Running</span>
                        </div>
                        @foreach ($queues as $queue)
                            <div wire:key="worker-queue-{{ $queue['name'] }}" class="{{ $row }} {{ $queueGrid }}">
                                <span class="{{ $strong }}">{{ $queue['name'] }}</span>
                                <span class="text-right tabular-nums">{{ $queue['waiting'] }}</span>
                                <span class="text-right tabular-nums">{{ $queue['delayed'] }}</span>
                                <span class="text-right tabular-nums">{{ $queue['running'] }}</span>
                            </div>
                        @endforeach
                    </div>
                </div>
            </x-application.settings-section>
        </div>
    </x-settings.layout>
</div>
