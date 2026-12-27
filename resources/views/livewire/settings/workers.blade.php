<div wire:poll.1s>
    <x-slot:title>
        Workers | Coolify
    </x-slot>

    @php
        $nodeGrid = 'grid-cols-[minmax(9rem,1fr)_5rem_6rem_5rem_10rem_6rem_5rem_5.5rem]';
        $jobGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_5rem_7rem_minmax(12rem,1fr)]';
        $queuedGrid = 'grid-cols-[minmax(12rem,1fr)_8rem_12rem_10rem]';
        $scheduleGrid = 'grid-cols-[minmax(16rem,1fr)_8rem_10rem_12rem_10rem]';
        $queueGrid = 'grid-cols-[minmax(10rem,1fr)_6rem_6rem_6rem]';
        $failedGrid = 'grid-cols-[minmax(12rem,16rem)_minmax(16rem,1fr)_12rem_8rem]';
        $row = 'data-table-row border-b border-neutral-200 text-[13px] text-neutral-700 last:border-b-0 dark:border-white/[0.07] dark:text-fg-dim';
        $strong = 'min-w-0 truncate font-medium text-neutral-950 dark:text-fg';
        $states = ['running' => ['Running', 'success'], 'paused' => ['Paused', 'warning'], 'stopping' => ['Stopping', 'warning']];
        // A host can have two processes for a short time during a restart.
        $safeToRestart = fn (string $host): bool => collect($nodes)->where('host', $host)
            ->every(fn (array $node): bool => $node['state'] === 'paused' && $node['jobs'] === []);
        $jobCount = array_sum(array_map(fn (array $node): int => count($node['jobs']), $nodes));
        $hasJobs = $jobCount > 0;
        // The queued and the delayed list have at most 50 jobs of each queue, so their counts come from the sizes of the queues.
        $lists = [
            'running' => ['label' => 'Running', 'title' => 'Running jobs', 'flush' => $hasJobs, 'count' => $jobCount],
            'queued' => ['label' => 'Queued', 'title' => 'Queued jobs', 'flush' => $queuedJobs->isNotEmpty(), 'count' => array_sum(array_column($queues, 'waiting')),
                'helper' => 'The next 50 jobs of each queue that wait for a worker. A new job is in the inbox until a worker moves it to its queue.'],
            'delayed' => ['label' => 'Delayed', 'title' => 'Delayed jobs', 'flush' => $delayedJobs->isNotEmpty(), 'count' => array_sum(array_column($queues, 'delayed')),
                'helper' => 'The next 50 jobs of each queue that no worker can start yet, for example scheduled jobs with a delay and retries. The one that starts first is at the top.'],
            'failed' => ['label' => 'Failed', 'title' => 'Failed jobs', 'flush' => $failedJobs->isNotEmpty(), 'count' => $failedJobs->total(),
                'helper' => 'The newest 100 jobs that failed. Coolify deletes a failed job after one day.'],
            'schedule' => ['label' => 'Schedule', 'title' => 'Schedule', 'flush' => $scheduledEvents->isNotEmpty(),
                'helper' => 'The recurring events that Coolify starts itself. Your backups and scheduled tasks start through scheduled:dispatch.'],
            'queues' => ['label' => 'Queues', 'title' => 'Queues', 'flush' => true,
                'helper' => 'The jobs that wait for a Go worker. The queues of Horizon are not in this list.'],
        ];
        $tab = isset($lists[$tab]) ? $tab : 'running';
    @endphp

    @if ($selected)
        <x-modal-input title="Failed job" wireOpen="failedJobOpen" :wireIgnore="false" :closeEvent="false" isLarge>
            <x-slot:content><span></span></x-slot:content>
            <div class="flex flex-col gap-5">
                <div class="grid gap-4 sm:grid-cols-2">
                    <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">Job</p><p class="mt-1 text-sm font-medium break-all">{{ $selected['class'] }}</p></div>
                    <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">Failed</p><p class="mt-1 text-sm font-medium">{{ gmdate('Y-m-d H:i:s', $selected['failed_at']) }} UTC</p></div>
                    <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">Queue</p><p class="mt-1 text-sm font-medium">{{ $selected['queue'] ?? '-' }}</p></div>
                    <div class="min-w-0"><p class="text-xs text-neutral-500 dark:text-fg-dim">UUID</p><p class="mt-1 text-sm font-medium break-all">{{ $selected['uuid'] }}</p></div>
                    @if ($selected['tags'] !== [])
                        <div class="min-w-0 sm:col-span-2"><p class="text-xs text-neutral-500 dark:text-fg-dim">Related records</p><p class="mt-1 text-sm font-medium break-all">{{ implode(', ', $selected['tags']) }}</p></div>
                    @endif
                </div>
                <div>
                    <div class="flex items-center justify-between"><p class="text-xs text-neutral-500 dark:text-fg-dim">Error</p><x-copy-button :value="$selected['exception']" label="Copy error" /></div>
                    <pre class="mt-1 max-h-[60vh] overflow-auto rounded-md bg-neutral-100 p-3 font-mono text-xs whitespace-pre-wrap break-words dark:bg-black/20">{{ $selected['exception'] ?: 'The job has no error text.' }}</pre>
                </div>
            </div>
        </x-modal-input>
    @endif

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
                        <div class="data-table min-w-[58rem]">
                            <div class="data-table-header {{ $nodeGrid }}">
                                <span>Host</span>
                                <span>Version</span>
                                <span>State</span>
                                <span>Scheduler</span>
                                <span>Started</span>
                                <span>Last report</span>
                                <span>Busy slots</span>
                                <span class="text-right">Actions</span>
                            </div>
                            @foreach ($nodes as $node)
                                <div wire:key="worker-node-{{ $node['id'] }}" class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                                    <div class="{{ $row }} {{ $nodeGrid }} border-b-0">
                                        <span class="{{ $strong }}" title="{{ $node['host'] }}">{{ $node['host'] }}</span>
                                        <span class="min-w-0 truncate" title="{{ $node['version'] }}">{{ $node['version'] }}</span>
                                        <span><x-status-badge :status="$states[$node['state']][0] ?? $node['state']"
                                                :type="$states[$node['state']][1] ?? 'neutral'" />
                                            @if ($safeToRestart($node['host']))
                                                <span class="block text-xs text-emerald-700 dark:text-emerald-400">Safe to restart</span>
                                            @endif
                                        </span>
                                        <span>{{ $node['scheduler'] ? 'Yes' : 'No' }}</span>
                                        <span class="tabular-nums">{{ gmdate('Y-m-d H:i:s', $node['started_at']) }} UTC</span>
                                        <span class="tabular-nums">{{ $this->formatDuration(now()->timestamp - $node['seen_at']) }} ago</span>
                                        <span class="tabular-nums">{{ array_sum(array_column($node['pools'], 'busy')) }} / {{ array_sum(array_column($node['pools'], 'slots')) }}</span>
                                        <span class="flex justify-end">
                                            @if ($node['state'] === 'paused')
                                                <x-forms.button wire:key="continue-{{ $node['id'] }}" wire:click="continueWorker({{ Js::from($node['host']) }})"
                                                    aria-label="Continue {{ $node['host'] }}">Continue</x-forms.button>
                                            @elseif ($node['state'] === 'running')
                                                <x-modal-confirmation wire:key="pause-{{ $node['id'] }}" title="Pause worker?"
                                                    warningMessage="You can continue this worker at any time. A pause ends after 7 days or when the worker restarts."
                                                    submitAction="pauseWorker({{ Js::from($node['host']) }})"
                                                    :actions="['The worker ' . $node['host'] . ' finishes its running jobs and takes no new one.', 'When no other worker runs, all jobs wait until you continue this worker.']"
                                                    :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Pause worker">
                                                    <x-slot:trigger>
                                                        <x-forms.button aria-label="Pause {{ $node['host'] }}">Pause</x-forms.button>
                                                    </x-slot:trigger>
                                                </x-modal-confirmation>
                                            @endif
                                        </span>
                                    </div>
                                    <div class="grid grid-cols-[repeat(auto-fit,minmax(6.75rem,1fr))] gap-x-4 gap-y-3 px-4 pt-1 pb-4">
                                        @foreach ($node['pools'] as $pool)
                                            <div class="min-w-0 text-xs" title="Queues: {{ implode(', ', $pool['queues'] ?? []) }}">
                                                <div class="truncate text-neutral-500 dark:text-fg-dim">{{ $pool['name'] }}</div>
                                                <div @class(['tabular-nums', 'font-medium text-neutral-950 dark:text-fg' => $pool['busy'] > 0, 'text-neutral-500 dark:text-fg-dim' => $pool['busy'] === 0])>{{ $pool['busy'] }} / {{ $pool['slots'] }}</div>
                                                <div role="meter" aria-label="Busy slots of {{ $pool['name'] }}" aria-valuemin="0" aria-valuemax="{{ $pool['slots'] }}" aria-valuenow="{{ $pool['busy'] }}" class="mt-1.5 h-1.5 overflow-hidden rounded-full bg-neutral-200 dark:bg-white/10">
                                                    @if ($pool['busy'] > 0)
                                                        <div @class(['h-full min-w-1.5 rounded-full transition-[width] duration-300', 'bg-orange-400 dark:bg-warning' => $pool['busy'] >= $pool['slots'], 'bg-accent' => $pool['busy'] < $pool['slots']]) style="width: {{ min(100, $pool['busy'] / $pool['slots'] * 100) }}%"></div>
                                                    @endif
                                                </div>
                                            </div>
                                        @endforeach
                                    </div>
                                </div>
                            @endforeach
                        </div>
                    </div>
                @endif
            </x-application.settings-section>

            <x-application.settings-section :title="$lists[$tab]['title']" :helper="$lists[$tab]['helper'] ?? null" :flush="$lists[$tab]['flush']">
                <x-slot:actions>
                    <div role="group" aria-label="Lists" class="flex max-w-full min-w-0 items-center gap-0.5 overflow-x-auto rounded-[10px] border border-neutral-200 bg-neutral-100 p-1 dark:border-white/[0.07] dark:bg-white/[0.035]">
                        @foreach ($lists as $key => $list)
                            <button type="button" wire:key="workers-tab-{{ $key }}" wire:click="$set('tab', '{{ $key }}')" aria-pressed="{{ $key === $tab ? 'true' : 'false' }}"
                                @class(['app-tab shrink-0 cursor-pointer', 'app-tab-active' => $key === $tab])>
                                {{ $list['label'] }}
                                @if (($list['count'] ?? 0) > 0)
                                    <span @class(['tabular-nums', 'text-red-600 dark:text-red-400' => $key === 'failed', 'opacity-60' => $key !== 'failed'])>{{ $list['count'] }}</span>
                                @endif
                            </button>
                        @endforeach
                    </div>
                </x-slot:actions>
                {{-- The key gives each list its own page size control. --}}
                <div wire:key="workers-list-{{ $tab }}">
                    @switch($tab)
                        @case('running')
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
                            @break
                        @case('queued')
                            @if ($queuedJobs->isEmpty())
                                <x-empty size="sm" title="No queued jobs" />
                            @else
                                <div class="overflow-x-auto">
                                    <div class="data-table min-w-[44rem]">
                                        <div class="data-table-header {{ $queuedGrid }}">
                                            <span>Job</span>
                                            <span>Queue</span>
                                            <span>Queued</span>
                                            <span>Status</span>
                                        </div>
                                        {{-- No wire:key: a job can be in two queues for a moment. --}}
                                        @foreach ($queuedJobs as $job)
                                            <div class="{{ $row }} {{ $queuedGrid }}">
                                                <span class="{{ $strong }}" title="{{ $job['class'] }}">{{ class_basename($job['class']) }}</span>
                                                <span>{{ $job['queue'] }}</span>
                                                <span class="tabular-nums">{{ $job['queued_at'] === null ? '-' : gmdate('Y-m-d H:i:s', $job['queued_at']) . ' UTC' }}</span>
                                                <span class="tabular-nums">{{ $job['queued_at'] === null ? 'Waiting' : 'Waiting ' . $this->formatDuration(now()->timestamp - $job['queued_at']) }}</span>
                                            </div>
                                        @endforeach
                                    </div>
                                </div>
                                <x-table-pagination :from="$queuedJobs->firstItem()" :to="$queuedJobs->lastItem()"
                                    :total="$queuedJobs->total()" :current-page="$queuedJobs->currentPage()"
                                    :last-page="$queuedJobs->lastPage()" wire-target="previousPage,nextPage,queuedPerPage"
                                    previous-action="previousPage('queuedPage')" next-action="nextPage('queuedPage')">
                                    <x-slot:pageSize>
                                        <x-page-size-select model="queuedPerPage" livewire storage-key="coolify.page-size.queued-jobs" />
                                    </x-slot:pageSize>
                                </x-table-pagination>
                            @endif
                            @break
                        @case('delayed')
                            @if ($delayedJobs->isEmpty())
                                <x-empty size="sm" title="No delayed jobs" />
                            @else
                                <div class="overflow-x-auto">
                                    <div class="data-table min-w-[44rem]">
                                        <div class="data-table-header {{ $queuedGrid }}">
                                            <span>Job</span>
                                            <span>Queue</span>
                                            <span>Starts</span>
                                            <span>Status</span>
                                        </div>
                                        {{-- No wire:key: a job can be in two queues for a moment. --}}
                                        @foreach ($delayedJobs as $job)
                                            <div class="{{ $row }} {{ $queuedGrid }}">
                                                <span class="{{ $strong }}" title="{{ $job['class'] }}">{{ class_basename($job['class']) }}</span>
                                                <span>{{ $job['queue'] }}</span>
                                                <span class="tabular-nums">{{ gmdate('Y-m-d H:i:s', $job['available_at']) }} UTC</span>
                                                <span class="tabular-nums">Starts in {{ $this->formatDuration($job['available_at'] - now()->timestamp) }}</span>
                                            </div>
                                        @endforeach
                                    </div>
                                </div>
                                <x-table-pagination :from="$delayedJobs->firstItem()" :to="$delayedJobs->lastItem()"
                                    :total="$delayedJobs->total()" :current-page="$delayedJobs->currentPage()"
                                    :last-page="$delayedJobs->lastPage()" wire-target="previousPage,nextPage,delayedPerPage"
                                    previous-action="previousPage('delayedPage')" next-action="nextPage('delayedPage')">
                                    <x-slot:pageSize>
                                        <x-page-size-select model="delayedPerPage" livewire storage-key="coolify.page-size.delayed-jobs" />
                                    </x-slot:pageSize>
                                </x-table-pagination>
                            @endif
                            @break
                        @case('failed')
                            @if ($failedJobs->isEmpty())
                                <x-empty size="sm" title="No failed jobs" />
                            @else
                                <div class="overflow-x-auto">
                                    <div class="data-table min-w-[56rem]">
                                        <div class="data-table-header {{ $failedGrid }}">
                                            <span>Job</span>
                                            <span>Error</span>
                                            <span>Failed</span>
                                            <span class="text-right">Actions</span>
                                        </div>
                                        @foreach ($failedJobs as $job)
                                            <div wire:key="failed-job-{{ $job['uuid'] }}" class="{{ $row }} {{ $failedGrid }}">
                                                <button type="button" wire:click="showFailedJob('{{ $job['uuid'] }}')" aria-label="Show details of {{ class_basename($job['class']) }}"
                                                    class="col-span-3 grid cursor-pointer grid-cols-subgrid items-center rounded-sm text-left outline-0 focus-visible:ring-1 focus-visible:ring-accent">
                                                    <span class="{{ $strong }}" title="{{ $job['class'] }}">{{ class_basename($job['class']) }}</span>
                                                    <span class="min-w-0 truncate" title="{{ $job['error'] }}">{{ $job['error'] }}</span>
                                                    <span class="tabular-nums">{{ gmdate('Y-m-d H:i:s', $job['failed_at']) }} UTC</span>
                                                </button>
                                                <span class="flex items-center justify-end gap-1">
                                                    <x-forms.button wire:click="retryFailedJob('{{ $job['uuid'] }}')"
                                                        aria-label="Retry {{ class_basename($job['class']) }}">Retry</x-forms.button>
                                                    <x-modal-confirmation title="Delete failed job?"
                                                        submitAction="deleteFailedJob('{{ $job['uuid'] }}')"
                                                        :actions="['The failed job ' . class_basename($job['class']) . ' is removed from this list. It does not run again.']"
                                                        :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Delete job">
                                                        <x-slot:trigger>
                                                            <button type="button" title="Delete" aria-label="Delete {{ class_basename($job['class']) }}"
                                                                class="icon-button text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300">
                                                                <x-reicon name="trash" class="size-3.5" />
                                                            </button>
                                                        </x-slot:trigger>
                                                    </x-modal-confirmation>
                                                </span>
                                            </div>
                                        @endforeach
                                    </div>
                                </div>
                                <x-table-pagination :from="$failedJobs->firstItem()" :to="$failedJobs->lastItem()"
                                    :total="$failedJobs->total()" :current-page="$failedJobs->currentPage()"
                                    :last-page="$failedJobs->lastPage()" wire-target="previousPage,nextPage,perPage"
                                    previous-action="previousPage" next-action="nextPage">
                                    <x-slot:pageSize>
                                        <x-page-size-select model="perPage" livewire storage-key="coolify.page-size.failed-jobs" />
                                    </x-slot:pageSize>
                                </x-table-pagination>
                            @endif
                            @break
                        @case('schedule')
                            @if ($scheduledEvents->isEmpty())
                                <x-empty size="sm" title="No schedule" description="No Go worker runs the schedule now, so PHP runs it." />
                            @else
                                <div class="overflow-x-auto">
                                    <div class="data-table min-w-[52rem]">
                                        <div class="data-table-header {{ $scheduleGrid }}">
                                            <span>Event</span>
                                            <span>Cron</span>
                                            <span>Time zone</span>
                                            <span>Next run</span>
                                            <span>Status</span>
                                        </div>
                                        {{-- No wire:key: two events can have the same name. --}}
                                        @foreach ($scheduledEvents as $event)
                                            <div class="{{ $row }} {{ $scheduleGrid }}">
                                                <span class="{{ $strong }}" title="{{ $event['name'] }}">{{ class_basename($event['name']) }}</span>
                                                <span class="font-mono text-xs">{{ $event['cron'] }}</span>
                                                <span class="min-w-0 truncate" title="{{ $event['timezone'] }}">{{ $event['timezone'] }}</span>
                                                <span class="tabular-nums">{{ $event['next_run_at'] === null ? '-' : gmdate('Y-m-d H:i:s', $event['next_run_at']) . ' UTC' }}</span>
                                                <span class="tabular-nums">{{ $event['next_run_at'] === null ? 'Never' : 'Starts in ' . $this->formatDuration($event['next_run_at'] - now()->timestamp) }}</span>
                                            </div>
                                        @endforeach
                                    </div>
                                </div>
                                <x-table-pagination :from="$scheduledEvents->firstItem()" :to="$scheduledEvents->lastItem()"
                                    :total="$scheduledEvents->total()" :current-page="$scheduledEvents->currentPage()"
                                    :last-page="$scheduledEvents->lastPage()" wire-target="previousPage,nextPage,schedulePerPage"
                                    previous-action="previousPage('schedulePage')" next-action="nextPage('schedulePage')">
                                    <x-slot:pageSize>
                                        <x-page-size-select model="schedulePerPage" livewire storage-key="coolify.page-size.schedule" />
                                    </x-slot:pageSize>
                                </x-table-pagination>
                            @endif
                            @break
                        @case('queues')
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
                            @break
                    @endswitch
                </div>
            </x-application.settings-section>
        </div>
    </x-settings.layout>
</div>
