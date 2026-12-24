<script lang="ts">
    // The log viewer of livewire/project/cluster-application/partials/deployment.blade.php (its Alpine x-data): the Build
    // and Deploy steps of one deployment with find, timestamps, copy, download, and "Cancel build". The section polls the
    // lines; log lines are user output, so they render as text.
    import type { Snippet } from 'svelte';
    import { onDestroy } from 'svelte';
    import { sectionRequest, type SectionRefresh } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import { toast } from '@/lib/toast';
    import type { ClusterDeploymentState, ClusterLogLine } from './clusterTypes';

    let { deployment, canDeploy, cancelUrl, refresh }: {
        deployment: ClusterDeploymentState;
        canDeploy: boolean;
        cancelUrl: string;
        refresh: SectionRefresh;
    } = $props();

    let fullscreen = $state(false);
    let showTimestamps = $state(true);
    let searchInput = $state('');
    let searchQuery = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    let cancelling = $state(false);
    let root = $state<HTMLDivElement>();
    let searchElement = $state<HTMLInputElement>();
    const findShortcutLabel = /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘F' : 'Ctrl+F';

    // Only the current step is open at first. A step that becomes active opens, and the finished one closes.
    const buildKey = $derived(`${deployment.uuid}-${deployment.build?.open}`);
    const deployKey = $derived(`${deployment.uuid}-${deployment.deployOpen}`);
    let toggledBuild = $state<string | null>(null);
    let toggledDeploy = $state<string | null>(null);
    const buildOpen = $derived((deployment.build?.open ?? false) !== (toggledBuild === buildKey));
    const deployOpen = $derived(deployment.deployOpen !== (toggledDeploy === deployKey));

    const query = $derived(searchQuery.trim().toLowerCase());
    const text = (line: ClusterLogLine): string => `${line.timestamp} ${line.line}`;
    const matches = (line: ClusterLogLine): boolean => !query || text(line).toLowerCase().includes(query);
    const matchCount = $derived(query ? [...(deployment.build?.lines ?? []), ...deployment.lines].filter(matches).length : 0);

    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (searchQuery = searchInput), 300);
    }
    onDestroy(() => clearTimeout(searchTimer));

    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        searchQuery = '';
    }

    function visibleLogs(): string {
        return [...(buildOpen ? (deployment.build?.lines ?? []) : []), ...(deployOpen ? deployment.lines : [])]
            .filter(matches)
            .map((line) => text(line).replace(/\s+/g, ' ').trim())
            .filter(Boolean)
            .join('\n');
    }

    function copyLogs(): void {
        const content = visibleLogs();
        if (!content) {
            return;
        }
        if (!navigator.clipboard?.writeText) {
            toast('error', 'Error', 'Clipboard is not available. Please use HTTPS or localhost.');
            return;
        }
        navigator.clipboard.writeText(content)
            .then(() => toast('success', 'Success', 'Logs copied to clipboard.'))
            .catch(() => toast('error', 'Error', 'Failed to copy logs to clipboard.'));
    }

    function downloadLogs(): void {
        const content = visibleLogs();
        if (!content) {
            return;
        }
        const url = URL.createObjectURL(new Blob([content], { type: 'text/plain' }));
        const link = document.createElement('a');
        link.href = url;
        link.download = `deployment-${deployment.uuid}.txt`;
        link.click();
        URL.revokeObjectURL(url);
    }

    async function cancelBuild(): Promise<void> {
        if (!deployment.build) {
            return;
        }
        cancelling = true;
        await sectionRequest(cancelUrl, { build_uuid: deployment.build.uuid }, { reload: [] });
        await refresh();
        cancelling = false;
    }

    function handleFindShortcut(event: KeyboardEvent): void {
        const isFind = (event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key?.toLowerCase() === 'f';
        const active = document.activeElement as HTMLElement | null;
        if (!isFind || !searchElement || active === searchElement) {
            return;
        }
        if (!root?.contains(active) && (active?.isContentEditable || active?.matches('input, textarea, select'))) {
            return;
        }
        event.preventDefault();
        searchElement.focus();
        searchElement.select();
    }

    const dot = (type: string | null, warning = 'bg-warning'): string =>
        ({ success: 'bg-emerald-500', warning, error: 'bg-red-500' })[type ?? ''] ?? 'bg-neutral-400 dark:bg-neutral-500';
    const deployStatus = $derived(deployment.deployStatus ?? deployment.status);
</script>

<svelte:window onkeydown={handleFindShortcut} />

{#snippet stepHeader(label: string, open: boolean, toggle: () => void, state: Snippet, duration: string | null)}
    <button type="button" onclick={toggle} aria-expanded={open}
        class="logs-viewer-step-header flex w-full items-center gap-2 py-1 text-left font-sans text-xs text-neutral-600 hover:text-black dark:text-fg-dim dark:hover:text-white">
        <span class={['flex shrink-0 transition-transform', !open && '-rotate-90']}><Reicon name="chevron-down" class="size-3.5" /></span>
        <span class="font-medium text-neutral-950 dark:text-fg">{label}</span>
        {@render state()}
        {#if duration}
            <span class="ml-auto tabular-nums text-neutral-500 dark:text-fg-faint">{duration}</span>
        {/if}
    </button>
{/snippet}

{#snippet buildState()}
    {#if deployment.build}
        {#if deployment.build.isActive}
            <Loading compact />
        {:else}
            <span class={['size-2 shrink-0 rounded-full', dot(deployment.build.statusType, 'bg-neutral-400 dark:bg-neutral-500')]}></span>
        {/if}
        <span>{deployment.build.status}</span>
    {/if}
{/snippet}

{#snippet deployState()}
    {#if deployment.deployStarted}
        {#if deployStatus === 'Queued' || deployStatus === 'In progress'}
            <Loading compact />
        {:else}
            <span class={['size-2 shrink-0 rounded-full', dot(deployment.statusType)]}></span>
        {/if}
        <span>{deployStatus}</span>
    {/if}
{/snippet}

{#snippet logLines(lines: ClusterLogLine[])}
    {#each lines as line, index (index)}
        <div data-log-line class={['log-line logs-viewer-line', !matches(line) && 'hidden']}>
            {#if showTimestamps}<span class="logs-viewer-timestamp">{line.timestamp}</span>{/if}
            <span class={['logs-viewer-line-text', line.stderr && 'text-red-500']}>{line.line}</span>
        </div>
    {/each}
{/snippet}

{#snippet menuTrigger(title: string, label: string, path: string, open: boolean)}
    <button type="button" {title} class="button" aria-haspopup="menu" aria-expanded={open}>
        <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
            <path stroke-linecap="round" stroke-linejoin="round" d={path} />
        </svg>
        <span>{label}</span>
        <Reicon name="chevron-down" class={['size-3 transition-transform', open && 'rotate-180']} />
    </button>
{/snippet}

<div bind:this={root} class="flex h-[calc(100dvh-8rem)] min-h-[32rem] w-full min-w-0 flex-col overflow-hidden xl:h-[32rem] xl:min-h-0 xl:flex-none 2xl:sticky 2xl:top-4 2xl:h-[calc(100dvh-10rem)] 2xl:min-h-[32rem]">
    <div class={fullscreen ? 'fullscreen flex flex-col' : 'flex flex-1 min-h-0 flex-col overflow-hidden'}>
        <div class={['logs-viewer flex min-h-0 w-full flex-col overflow-hidden bg-white text-neutral-800 dark:bg-log dark:text-neutral-100', fullscreen ? 'h-full' : 'flex-1 rounded-xl border border-neutral-200 shadow-sm dark:border-coolgray-200']}>
            <div class="logs-viewer-toolbar">
                <div class="logs-viewer-toolbar-controls">
                    <div class="logs-viewer-primary">
                        <div class="logs-viewer-actions">
                            {#if !fullscreen}
                                <button type="button" title="Fullscreen" onclick={() => (fullscreen = true)} class="logs-viewer-btn">
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="none" stroke="currentColor" stroke-width="2">
                                        <path stroke-linecap="round" stroke-linejoin="round" d="M4 20l6-6m-6 6v-5m0 5h5M20 4l-6 6m6-6v5m0-5h-5" />
                                    </svg>
                                </button>
                            {:else}
                                <button type="button" title="Minimize" onclick={() => (fullscreen = false)} class="logs-viewer-btn">
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                        <path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 14h4m0 0v4m0-4l-6 6m14-10h-4m0 0V6m0 4l6-6" />
                                    </svg>
                                </button>
                            {/if}
                        </div>
                        <span class="flex shrink-0 items-center gap-1.5 text-xs font-medium text-neutral-600 dark:text-fg-dim">
                            {#if deployment.isActive}
                                <Loading compact />
                            {:else}
                                <span class={['size-2 shrink-0 rounded-full', dot(deployment.statusType, 'bg-warning motion-safe:animate-pulse')]}></span>
                            {/if}
                            {deployment.status}
                        </span>
                    </div>
                    <div class="logs-viewer-end">
                        {#if deployment.build?.isActive && canDeploy}
                            <div class="logs-viewer-deployment-actions">
                                <div class="flex flex-wrap items-center justify-end gap-2">
                                    <ModalConfirmation title="Cancel this build?" actions={['The build stops, and this deployment does not start.']}
                                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Cancel build"
                                        onsubmit={async () => { await cancelBuild(); return true; }}>
                                        {#snippet content()}<Button isError class="logs-viewer-deployment-btn logs-viewer-cancel-btn" loading={cancelling}>Cancel build</Button>{/snippet}
                                    </ModalConfirmation>
                                </div>
                            </div>
                        {/if}
                        <div class="logs-viewer-search relative">
                            <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                            <input type="search" bind:this={searchElement} bind:value={searchInput} oninput={onSearchInput} placeholder="Find in logs"
                                aria-label="Find in logs" aria-keyshortcuts={findShortcutLabel === '⌘F' ? 'Meta+F' : 'Control+F'}
                                class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
                            {#if !searchQuery}
                                <kbd aria-hidden="true"
                                    class="pointer-events-none absolute top-1/2 right-2 z-10 -translate-y-1/2 rounded border border-neutral-200 px-1 font-sans text-[10px] leading-4 text-neutral-400 dark:border-white/[0.08] dark:text-fg-faint">{findShortcutLabel}</kbd>
                            {:else}
                                <button onclick={clearSearch} type="button"
                                    class="absolute top-1/2 right-2 z-10 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                                    aria-label="Clear search">
                                    <Reicon name="x" class="size-3" />
                                </button>
                            {/if}
                        </div>
                        <div class="runtime-log-menus">
                            <TableDropdown panelClass="runtime-log-menu min-w-48! max-h-none!" role="menu">
                                {#snippet trigger(open)}
                                    {@render menuTrigger('View Options', 'View', 'M10.5 6h9.75M10.5 6a1.5 1.5 0 1 1-3 0m3 0a1.5 1.5 0 1 0-3 0M3.75 6H7.5m3 12h9.75m-9.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-3.75 0H7.5m9-6h3.75m-3.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-9.75 0h9.75', open)}
                                {/snippet}
                                {#snippet children()}
                                    <div>
                                        <p class="runtime-log-menu-label">Display</p>
                                        <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={showTimestamps} onclick={() => (showTimestamps = !showTimestamps)}>
                                            <span class="flex-1 text-left">Timestamps</span>
                                            {#if showTimestamps}<span>✓</span>{/if}
                                        </button>
                                    </div>
                                {/snippet}
                            </TableDropdown>
                            <TableDropdown panelClass="runtime-log-menu min-w-52!" role="menu">
                                {#snippet trigger(open)}
                                    {@render menuTrigger('Copy or Download Logs', 'Export', 'M3 16.5v2.25A2.25 2.25 0 0 0 5.25 21h13.5A2.25 2.25 0 0 0 21 18.75V16.5M16.5 12 12 16.5m0 0L7.5 12m4.5 4.5V3', open)}
                                {/snippet}
                                {#snippet children(close)}
                                    <div>
                                        <button type="button" role="menuitem" class="listbox-option" onclick={() => { copyLogs(); close(); }}>
                                            <span class="flex-1 text-left">Copy visible logs</span>
                                        </button>
                                        <button type="button" role="menuitem" class="listbox-option" onclick={() => { downloadLogs(); close(); }}>
                                            <span class="flex-1 text-left">Download visible logs</span>
                                        </button>
                                    </div>
                                {/snippet}
                            </TableDropdown>
                        </div>
                        <div class="logs-viewer-meta">
                            <!-- x-show: the span stays in the DOM, so the box is never :empty. -->
                            <span style:display={query ? null : 'none'} class="whitespace-nowrap text-xs text-neutral-500">{matchCount} matches</span>
                        </div>
                    </div>
                </div>
            </div>
            <div class="logs-viewer-viewport scrollbar flex min-h-40 flex-1 flex-col overflow-x-hidden overflow-y-auto">
                <div id="logs" class="flex min-w-0 flex-col font-logs text-[11px] leading-relaxed sm:text-xs">
                    {#if query && matchCount === 0}
                        <div class="py-2 text-neutral-500">No matches found.</div>
                    {/if}
                    {#if deployment.build}
                        <div class="mb-2 border-b border-neutral-200 pb-2 dark:border-white/[0.08]">
                            {@render stepHeader('Build', buildOpen, () => (toggledBuild = toggledBuild === buildKey ? null : buildKey), buildState, deployment.build.duration)}
                            {#if buildOpen}
                                <div class="flex min-w-0 flex-col">
                                    {@render logLines(deployment.build.lines)}
                                    {#if deployment.build.lines.length === 0}
                                        <span class="font-logs text-neutral-400">{deployment.build.isActive ? 'Waiting for the build to start…' : 'This build wrote no output.'}</span>
                                    {/if}
                                </div>
                            {/if}
                        </div>
                    {/if}
                    <div>
                        {#if deployment.build}
                            {@render stepHeader('Deploy', deployOpen, () => (toggledDeploy = toggledDeploy === deployKey ? null : deployKey), deployState, deployment.duration)}
                        {/if}
                        {#if deployOpen}
                            <div class="flex min-w-0 flex-col">
                                {@render logLines(deployment.lines)}
                                {#if deployment.lines.length === 0}
                                    <span class="mb-2 font-logs text-neutral-400">{deployment.deployNote ?? 'No logs yet.'}</span>
                                {/if}
                            </div>
                        {/if}
                    </div>
                </div>
            </div>
        </div>
    </div>
</div>
