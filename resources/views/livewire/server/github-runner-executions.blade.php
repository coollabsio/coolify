<div>
    @if ($executions->onFirstPage())
        <div wire:poll.10s class="hidden"></div>
    @endif

    @if ($hasAnyRunner)
        <div
            class="flex flex-col gap-2 border-b border-neutral-200 p-3 sm:flex-row sm:items-center dark:border-white/[0.08]">
            <div class="relative min-w-0 flex-1 sm:max-w-sm">
                <x-reicon name="search"
                    class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                <input wire:model.live.debounce.300ms="search" type="search" placeholder="Search repository or workflow"
                    aria-label="Search runners"
                    class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
            </div>
            <div class="sm:w-40">
                <x-forms.listbox id="status" htmlId="github-runner-status-filter" live :options="[
                    ['value' => 'all', 'label' => 'All statuses'],
                    ['value' => 'active', 'label' => 'Active', 'dot' => 'warning'],
                    ['value' => 'completed', 'label' => 'Completed', 'dot' => 'success'],
                    ['value' => 'failed', 'label' => 'Failed', 'dot' => 'error'],
                    ['value' => 'cancelled', 'label' => 'Cancelled', 'dot' => 'neutral'],
                ]" />
            </div>
        </div>
    @endif

    <div class="transition-opacity" wire:loading.class="opacity-50 pointer-events-none"
        wire:target="search,status,perPage,resetFilters,previousPage,nextPage,setPage">
        @forelse ($executions as $execution)
            <div wire:key="github-runner-execution-{{ $execution->uuid }}"
                class="flex items-center gap-4 border-b border-neutral-200 px-4 py-3 last:border-b-0 dark:border-white/[0.08]">
                <div class="shrink-0 sm:w-28">
                    <x-status-badge :status="$execution->status->label()" :pulse="$execution->isActive()" :type="match ($execution->status) {
                        \App\Enums\GithubRunnerStatus::Completed => $execution->conclusion === 'success' ? 'success' : 'neutral',
                        \App\Enums\GithubRunnerStatus::Failed, \App\Enums\GithubRunnerStatus::TimedOut => 'error',
                        \App\Enums\GithubRunnerStatus::Cancelled => 'neutral',
                        default => 'warning',
                    }" />
                </div>
                <div class="min-w-0 flex-1">
                    <p class="truncate text-sm font-medium text-neutral-950 dark:text-fg">
                        {{ $execution->repository_full_name ?? 'Unknown repository' }}
                        @if ($execution->workflow_name || $execution->job_name)
                            <span class="font-normal text-neutral-500 dark:text-fg-dim">
                                · {{ collect([$execution->workflow_name, $execution->job_name])->filter()->implode(' / ') }}
                            </span>
                        @endif
                    </p>
                    <p class="mt-0.5 truncate text-xs text-neutral-500 dark:text-fg-dim">
                        <time datetime="{{ $execution->created_at->toIso8601String() }}"
                            title="{{ $execution->created_at->toDayDateTimeString() }}">{{ $execution->created_at->diffForHumans() }}</time>
                        @if ($execution->duration())
                            · ran {{ $execution->duration() }}
                        @endif
                        @if ($execution->conclusion)
                            · {{ $execution->conclusion }}
                        @endif
                        @if ($execution->error_message)
                            · {{ $execution->error_message }}
                        @endif
                    </p>
                </div>
                <div class="flex shrink-0 items-center gap-2">
                    @if ($execution->workflowJobUrl())
                        <a href="{{ $execution->workflowJobUrl() }}" target="_blank" rel="noopener noreferrer"
                            class="button">
                            Open
                            <x-external-link />
                        </a>
                    @endif
                    @if ($execution->isActive())
                        @can('update', $server)
                            <x-modal-confirmation title="Cancel this runner?" buttonTitle="Cancel"
                                submitAction="cancel({{ $execution->id }})" :actions="[
                                    'The runner will be stopped and removed.',
                                    'A running workflow job fails.',
                                ]"
                                :confirmWithText="false" :confirmWithPassword="false"
                                step2ButtonText="Cancel Runner" isErrorButton />
                        @endcan
                    @endif
                </div>
            </div>
        @empty
            @if ($hasAnyRunner)
                <x-empty size="sm" title="No matching runners"
                    description="No runner matches the search or the status filter." icon-name="search">
                    <x-slot:actions>
                        <x-forms.button wire:click="resetFilters">Reset filters</x-forms.button>
                    </x-slot:actions>
                </x-empty>
            @else
                <x-empty size="sm" title="No runners yet"
                    description="Workflow jobs that ask for this server's labels appear here." icon-name="servers" />
            @endif
        @endforelse
    </div>

    @if ($executions->total() > 0)
        <x-table-pagination :from="$executions->firstItem() ?? 0" :to="$executions->lastItem() ?? 0" :total="$executions->total()"
            :current-page="$executions->currentPage()" :last-page="$executions->lastPage()"
            :min-page-size="min(10, $perPage)" wire-target="previousPage,nextPage,setPage,perPage" previous-action="previousPage('runnersPage')"
            next-action="nextPage('runnersPage')">
            <x-slot:pageSize>
                <x-page-size-select model="perPage" livewire :selected="$perPage"
                    storage-key="coolify.page-size.github-runners" />
            </x-slot:pageSize>
        </x-table-pagination>
    @endif
</div>
