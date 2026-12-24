{{-- Matches the v4 deployment page: history and log stack, and sit side by side from 2xl. --}}
<div class="flex min-w-0 flex-col gap-4 2xl:grid 2xl:grid-cols-[24rem_minmax(0,1fr)] 2xl:items-start">
@include('livewire.project.cluster-application.partials.deployment-history', ['selectedDeploymentUuid' => $selectedDeployment['uuid']])

<div x-data="{
    fullscreen: false,
    showTimestamps: true,
    searchQuery: '',
    matchCount: 0,
    deploymentId: @js($selectedDeployment['uuid']),
    applySearch() {
        const query = this.searchQuery.trim().toLowerCase();
        let count = 0;
        this.$root.querySelectorAll('[data-log-line]').forEach(line => {
            const matches = !query || (line.dataset.logContent || '').toLowerCase().includes(query);
            line.classList.toggle('hidden', !matches);
            if (matches && query) count++;
        });
        this.matchCount = query ? count : 0;
    },
    visibleLogs() {
        return Array.from(this.$root.querySelectorAll('[data-log-line]:not(.hidden)'))
            .filter(line => !line.closest('[x-show]') || line.closest('[x-show]').style.display !== 'none')
            .map(line => line.textContent.replace(/\s+/g, ' ').trim())
            .filter(Boolean)
            .join(String.fromCharCode(10));
    },
    copyLogs() {
        const content = this.visibleLogs();
        if (!content) return;
        if (!navigator.clipboard?.writeText) {
            Livewire.dispatch('error', ['Clipboard is not available. Please use HTTPS or localhost.']);
            return;
        }
        navigator.clipboard.writeText(content)
            .then(() => Livewire.dispatch('success', ['Logs copied to clipboard.']))
            .catch(() => Livewire.dispatch('error', ['Failed to copy logs to clipboard.']));
    },
    downloadLogs() {
        const content = this.visibleLogs();
        if (!content) return;
        const url = URL.createObjectURL(new Blob([content], { type: 'text/plain' }));
        const link = document.createElement('a');
        link.href = url;
        link.download = 'deployment-' + this.deploymentId + '.txt';
        link.click();
        URL.revokeObjectURL(url);
    },
    findShortcutLabel: /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘F' : 'Ctrl+F',
    handleFindShortcut(event) {
        const isFind = (event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key?.toLowerCase() === 'f';
        if (!isFind) return;
        const active = document.activeElement;
        if (active === this.$refs.search) return;
        if (!this.$root.contains(active) && (active?.isContentEditable || active?.matches('input, textarea, select'))) return;
        event.preventDefault();
        this.$refs.search.focus();
        this.$refs.search.select();
    },
    commitCleanup: null,
    init() {
        this.$watch('searchQuery', () => this.applySearch());
        this.commitCleanup = Livewire.hook('commit', ({ succeed }) => succeed(() => this.$nextTick(() => this.applySearch())));
    },
    destroy() {
        if (typeof this.commitCleanup === 'function') this.commitCleanup();
    }
}" @keydown.window="handleFindShortcut($event)" class="flex h-[calc(100dvh-8rem)] min-h-[32rem] w-full min-w-0 flex-col overflow-hidden xl:h-[32rem] xl:min-h-0 xl:flex-none 2xl:sticky 2xl:top-4 2xl:h-[calc(100dvh-10rem)] 2xl:min-h-[32rem]">
    <div :class="fullscreen ? 'fullscreen flex flex-col' : 'flex flex-1 min-h-0 flex-col overflow-hidden'">
        <div class="logs-viewer flex min-h-0 w-full flex-col overflow-hidden bg-white text-neutral-800 dark:bg-log dark:text-neutral-100"
            :class="fullscreen ? 'h-full' : 'flex-1 rounded-xl border border-neutral-200 shadow-sm dark:border-coolgray-200'">
            <div class="logs-viewer-toolbar">
                <div class="logs-viewer-toolbar-controls">
                    {{-- Same layout as the v4 deployment log: fullscreen, status, search, View and Export menus. --}}
                    <div class="logs-viewer-primary">
                        <div class="logs-viewer-actions">
                            <button type="button" title="Fullscreen" x-show="!fullscreen" x-on:click="fullscreen = true"
                                class="logs-viewer-btn">
                                <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="none"
                                    stroke="currentColor" stroke-width="2">
                                    <path stroke-linecap="round" stroke-linejoin="round"
                                        d="M4 20l6-6m-6 6v-5m0 5h5M20 4l-6 6m6-6v5m0-5h-5" />
                                </svg>
                            </button>
                            <button type="button" title="Minimize" x-show="fullscreen" x-on:click="fullscreen = false"
                                class="logs-viewer-btn">
                                <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                    <path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round"
                                        stroke-width="2" d="M6 14h4m0 0v4m0-4l-6 6m14-10h-4m0 0V6m0 4l6-6" />
                                </svg>
                            </button>
                        </div>
                        <span class="flex shrink-0 items-center gap-1.5 text-xs font-medium text-neutral-600 dark:text-fg-dim">
                            {{-- Like the v4 deployment log: a spinner while the deployment is queued or runs. --}}
                            @if ($selectedDeployment['isActive'])
                                <x-loading compact />
                            @else
                            <span @class([
                                'size-2 shrink-0 rounded-full',
                                'bg-emerald-500' => $selectedDeployment['statusType'] === 'success',
                                'bg-warning motion-safe:animate-pulse' => $selectedDeployment['statusType'] === 'warning',
                                'bg-red-500' => $selectedDeployment['statusType'] === 'error',
                                'bg-neutral-400 dark:bg-neutral-500' => ! in_array($selectedDeployment['statusType'], ['success', 'warning', 'error'], true),
                            ])></span>
                            @endif
                            {{ $selectedDeployment['status'] }}
                        </span>
                    </div>
                    <div class="logs-viewer-end">
                        {{-- Like the v4 deployment log: the cancel action sits in the toolbar while the build runs. --}}
                        @if (($selectedDeployment['build']['isActive'] ?? false) && auth()->user()->can('deploy', $workload))
                            <div class="logs-viewer-deployment-actions">
                                <div class="flex flex-wrap items-center justify-end gap-2">
                                    <x-modal-confirmation wire:key="cancel-build-{{ $selectedDeployment['build']['uuid'] }}" title="Cancel this build?"
                                        submitAction="cancelBuild('{{ $selectedDeployment['build']['uuid'] }}')"
                                        :actions="['The build stops, and this deployment does not start.']"
                                        :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Cancel build">
                                        <x-slot:content>
                                            <x-forms.button isError class="logs-viewer-deployment-btn logs-viewer-cancel-btn">Cancel build</x-forms.button>
                                        </x-slot:content>
                                    </x-modal-confirmation>
                                </div>
                            </div>
                        @endif
                        <div class="logs-viewer-search relative">
                            <x-reicon name="search"
                                class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                            <input type="search" x-ref="search" x-model.debounce.300ms="searchQuery" placeholder="Find in logs"
                                aria-label="Find in logs" :aria-keyshortcuts="findShortcutLabel === '⌘F' ? 'Meta+F' : 'Control+F'"
                                class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
                            <kbd x-cloak x-show="!searchQuery" x-text="findShortcutLabel" aria-hidden="true"
                                class="pointer-events-none absolute top-1/2 right-2 z-10 -translate-y-1/2 rounded border border-neutral-200 px-1 font-sans text-[10px] leading-4 text-neutral-400 dark:border-white/[0.08] dark:text-fg-faint"></kbd>
                            <button x-cloak x-show="searchQuery" x-on:click="searchQuery = ''" type="button"
                                class="absolute top-1/2 right-2 z-10 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                                aria-label="Clear search">
                                <x-reicon name="x" class="size-3" />
                            </button>
                        </div>
                        <div class="runtime-log-menus">
                            <x-table.dropdown panel-class="runtime-log-menu min-w-48! max-h-none!" role="menu">
                                <x-slot:trigger><button type="button" title="View Options" class="button"
                                    aria-haspopup="menu" :aria-expanded="open">
                                    <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24"
                                        stroke-width="1.5" stroke="currentColor">
                                        <path stroke-linecap="round" stroke-linejoin="round"
                                            d="M10.5 6h9.75M10.5 6a1.5 1.5 0 1 1-3 0m3 0a1.5 1.5 0 1 0-3 0M3.75 6H7.5m3 12h9.75m-9.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-3.75 0H7.5m9-6h3.75m-3.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-9.75 0h9.75" />
                                    </svg>
                                    <span>View</span>
                                    <x-reicon name="chevron-down" class="size-3 transition-transform" ::class="open ? 'rotate-180' : ''" />
                                </button></x-slot:trigger>
                                <div>
                                    <p class="runtime-log-menu-label">Display</p>
                                    <button type="button" class="listbox-option" role="menuitemcheckbox"
                                        :aria-checked="showTimestamps" x-on:click="showTimestamps = !showTimestamps">
                                        <span class="flex-1 text-left">Timestamps</span>
                                        <span x-show="showTimestamps">✓</span>
                                    </button>
                                </div>
                            </x-table.dropdown>
                            <x-table.dropdown panel-class="runtime-log-menu min-w-52!" role="menu">
                                <x-slot:trigger><button type="button" title="Copy or Download Logs" class="button"
                                    aria-haspopup="menu" :aria-expanded="open">
                                    <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24"
                                        stroke-width="1.5" stroke="currentColor">
                                        <path stroke-linecap="round" stroke-linejoin="round"
                                            d="M3 16.5v2.25A2.25 2.25 0 0 0 5.25 21h13.5A2.25 2.25 0 0 0 21 18.75V16.5M16.5 12 12 16.5m0 0L7.5 12m4.5 4.5V3" />
                                    </svg>
                                    <span>Export</span>
                                    <x-reicon name="chevron-down" class="size-3 transition-transform" ::class="open ? 'rotate-180' : ''" />
                                </button></x-slot:trigger>
                                <div>
                                    <button type="button" role="menuitem" class="listbox-option" x-on:click="copyLogs(); open = false">
                                        <span class="flex-1 text-left">Copy visible logs</span>
                                    </button>
                                    <button type="button" role="menuitem" class="listbox-option" x-on:click="downloadLogs(); open = false">
                                        <span class="flex-1 text-left">Download visible logs</span>
                                    </button>
                                </div>
                            </x-table.dropdown>
                        </div>
                        <div class="logs-viewer-meta">
                            <span x-show="searchQuery.trim()" x-text="matchCount + ' matches'"
                                class="whitespace-nowrap text-xs text-neutral-500"></span>
                        </div>
                    </div>
                </div>
            </div>
            <div class="logs-viewer-viewport scrollbar flex min-h-40 flex-1 flex-col overflow-x-hidden overflow-y-auto">
                <div id="logs" class="flex min-w-0 flex-col font-logs text-[11px] leading-relaxed sm:text-xs">
                    <div x-show="searchQuery.trim() && matchCount === 0" class="py-2 text-neutral-500">
                        No matches found.
                    </div>
                    @if ($build = $selectedDeployment['build'])
                        <div wire:key="deployment-build-{{ $selectedDeployment['uuid'] }}-{{ $build['open'] ? 'open' : 'closed' }}" x-data="{ open: @js($build['open']) }" class="mb-2 border-b border-neutral-200 pb-2 dark:border-white/[0.08]">
                            <button type="button" x-on:click="open = !open" :aria-expanded="open"
                                class="logs-viewer-step-header flex w-full items-center gap-2 py-1 text-left font-sans text-xs text-neutral-600 hover:text-black dark:text-fg-dim dark:hover:text-white">
                                <span class="flex shrink-0 transition-transform" :class="open ? '' : '-rotate-90'"><x-reicon name="chevron-down" class="size-3.5" /></span>
                                <span class="font-medium text-neutral-950 dark:text-fg">Build</span>
                                @if ($build['isActive'])
                                    <x-loading compact />
                                @else
                                <span @class([
                                    'size-2 shrink-0 rounded-full',
                                    'bg-emerald-500' => $build['statusType'] === 'success',
                                    'bg-red-500' => $build['statusType'] === 'error',
                                    'bg-neutral-400 dark:bg-neutral-500' => ! in_array($build['statusType'], ['success', 'error'], true),
                                ])></span>
                                @endif
                                <span>{{ $build['status'] }}</span>
                                @if ($build['duration'])
                                    <span class="ml-auto tabular-nums text-neutral-500 dark:text-fg-faint">{{ $build['duration'] }}</span>
                                @endif
                            </button>
                            <div x-show="open" class="flex min-w-0 flex-col">
                                @forelse ($build['lines'] as $line)
                                    <div wire:key="deployment-build-log-{{ $loop->index }}"
                                        data-log-line data-log-content="{{ $line['timestamp'].' '.$line['line'] }}"
                                        class="log-line logs-viewer-line">
                                        <span x-show="showTimestamps" class="logs-viewer-timestamp">{{ $line['timestamp'] }}</span>
                                        <span @class(['logs-viewer-line-text', 'text-red-500' => $line['stderr']])>{{ $line['line'] }}</span>
                                    </div>
                                @empty
                                    <span class="font-logs text-neutral-400">{{ $build['isActive'] ? 'Waiting for the build to start…' : 'This build wrote no output.' }}</span>
                                @endforelse
                            </div>
                        </div>
                    @endif
                    {{-- The key changes with the current step, so the step that becomes active opens and the finished one closes. --}}
                    <div wire:key="deployment-deploy-{{ $selectedDeployment['uuid'] }}-{{ $selectedDeployment['deployOpen'] ? 'open' : 'closed' }}" x-data="{ open: @js($selectedDeployment['deployOpen']) }">
                    @if ($selectedDeployment['build'])
                        <button type="button" x-on:click="open = !open" :aria-expanded="open"
                            class="logs-viewer-step-header flex w-full items-center gap-2 py-1 text-left font-sans text-xs text-neutral-600 hover:text-black dark:text-fg-dim dark:hover:text-white">
                            <span class="flex shrink-0 transition-transform" :class="open ? '' : '-rotate-90'"><x-reicon name="chevron-down" class="size-3.5" /></span>
                            <span class="font-medium text-neutral-950 dark:text-fg">Deploy</span>
                            @if ($selectedDeployment['deployStarted'] ?? true)
                            @if (in_array($selectedDeployment['deployStatus'] ?? $selectedDeployment['status'], ['Queued', 'In progress'], true))
                                <x-loading compact />
                            @else
                            <span @class([
                                'size-2 shrink-0 rounded-full',
                                'bg-emerald-500' => $selectedDeployment['statusType'] === 'success',
                                'bg-warning' => $selectedDeployment['statusType'] === 'warning',
                                'bg-red-500' => $selectedDeployment['statusType'] === 'error',
                                'bg-neutral-400 dark:bg-neutral-500' => ! in_array($selectedDeployment['statusType'], ['success', 'warning', 'error'], true),
                            ])></span>
                            @endif
                            <span>{{ $selectedDeployment['deployStatus'] ?? $selectedDeployment['status'] }}</span>
                            @endif
                            @if ($selectedDeployment['duration'])
                                <span class="ml-auto tabular-nums text-neutral-500 dark:text-fg-faint">{{ $selectedDeployment['duration'] }}</span>
                            @endif
                        </button>
                    @endif
                    <div x-show="open" class="flex min-w-0 flex-col">
                    @forelse ($selectedDeployment['lines'] as $line)
                        <div wire:key="deployment-log-{{ $loop->index }}"
                            data-log-line data-log-content="{{ $line['timestamp'].' '.$line['line'] }}"
                            class="log-line logs-viewer-line">
                            <span x-show="showTimestamps" class="logs-viewer-timestamp">{{ $line['timestamp'] }}</span>
                            <span @class(['logs-viewer-line-text', 'text-red-500' => $line['stderr']])>{{ $line['line'] }}</span>
                        </div>
                    @empty
                        <span class="mb-2 font-logs text-neutral-400">{{ $selectedDeployment['deployNote'] ?? 'No logs yet.' }}</span>
                    @endforelse
                    </div>
                    </div>
                </div>
            </div>
        </div>
    </div>
</div>
</div>
