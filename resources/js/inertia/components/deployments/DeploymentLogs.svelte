<script lang="ts">
    // The log viewer of livewire/project/application/deployment/show.blade.php (its Alpine x-data) with
    // livewire:project.application.deployment-navbar (Force start, Cancel deployment). A running deployment reads
    // DeploymentController::state() on DeploymentLogUpdated of its private deployment.{uuid} channel (new lines or a
    // new status), or every 2 s without Reverb (Show::polling()); the actions answer the new state.
    // Log lines are user output: they render as text, never as HTML.
    import { router } from '@inertiajs/svelte';
    import { onDestroy, onMount, tick, untrack } from 'svelte';
    import { requestJson } from '@/components/server/api';
    import ImageScanGate from '@/components/resource/ImageScanGate.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import { getEcho } from '@/lib/echo';
    import { livePoll } from '@/lib/livePoll';
    import { toast } from '@/lib/toast';
    import type { DeploymentState } from './types';

    let {
        deployment,
        stateUrl,
        vulnerabilitiesUrl,
        fullscreen = $bindable(false),
        loading = false,
    }: {
        deployment: DeploymentState;
        /** DeploymentController::state() of this deployment. */
        stateUrl: string;
        vulnerabilitiesUrl: string;
        fullscreen?: boolean;
        /** wire:loading.class="opacity-60" wire:target="selectDeployment". */
        loading?: boolean;
    } = $props();

    type Answer = { toasts?: { type: 'success' | 'error' | 'info' | 'warning'; title: string; description?: string }[]; deployment?: DeploymentState; redirect?: string };

    // svelte-ignore state_referenced_locally (a new deployment remounts this component, see {#key} in the page)
    let view = $state<DeploymentState>(deployment);
    // svelte-ignore state_referenced_locally
    let alwaysScroll = $state(deployment.running);
    let followManuallyDisabled = false;
    let rafId: number | null = null;
    let scrollTimeout: ReturnType<typeof setTimeout> | null = null;
    let scrollDebounce: ReturnType<typeof setTimeout> | null = null;
    let isScrolling = false;
    let destroyed = false;
    let lastTouchY = 0;
    let showTimestamps = $state(true);
    let searchInput = $state('');
    let searchQuery = $state('');
    let searchTimer: ReturnType<typeof setTimeout> | undefined;
    let debugLoading = $state(false);
    let downloadingAllLogs = $state(false);
    let logsContainer = $state<HTMLDivElement>();
    let searchElement = $state<HTMLInputElement>();
    const findShortcutLabel = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘F' : 'Ctrl+F';

    const query = $derived(searchQuery.trim().toLowerCase());
    const shownLines = $derived(
        view.lines.map((line) => {
            const content = `${line.timestamp} ${line.text}`;
            return { ...line, matches: !query || content.toLowerCase().includes(query) };
        }),
    );
    const matchCount = $derived(query ? shownLines.filter((line) => line.matches).length : 0);
    const statusDot = $derived(
        { success: 'bg-emerald-500', warning: 'bg-warning motion-safe:animate-pulse', error: 'bg-red-500' }[view.statusType as string] ?? 'bg-neutral-400 dark:bg-neutral-500',
    );
    const queuedOrRunning = $derived(view.status === 'queued' || view.status === 'in_progress');

    /** highlightText(): the matches of the search as .log-highlight spans; text nodes only. */
    function segments(text: string): { text: string; match: boolean }[] {
        if (!query) {
            return [{ text, match: false }];
        }
        const parts: { text: string; match: boolean }[] = [];
        const lower = text.toLowerCase();
        let last = 0;
        let index = lower.indexOf(query, last);
        while (index !== -1) {
            if (index > last) {
                parts.push({ text: text.substring(last, index), match: false });
            }
            parts.push({ text: text.substring(index, index + query.length), match: true });
            last = index + query.length;
            index = lower.indexOf(query, last);
        }
        if (last < text.length) {
            parts.push({ text: text.substring(last), match: false });
        }
        return parts;
    }

    function onSearchInput(): void {
        clearTimeout(searchTimer);
        searchTimer = setTimeout(() => (searchQuery = searchInput), 300);
    }

    function clearSearch(): void {
        clearTimeout(searchTimer);
        searchInput = '';
        searchQuery = '';
    }

    function scrollToBottom(): void {
        if (destroyed || !logsContainer) {
            return;
        }
        isScrolling = true;
        logsContainer.scrollTop = logsContainer.scrollHeight;
        requestAnimationFrame(() => (isScrolling = false));
    }

    function cancelScrollLoop(): void {
        if (rafId) {
            cancelAnimationFrame(rafId);
            rafId = null;
        }
        if (scrollTimeout) {
            clearTimeout(scrollTimeout);
            scrollTimeout = null;
        }
        if (scrollDebounce) {
            clearTimeout(scrollDebounce);
            scrollDebounce = null;
        }
    }

    function disableFollow(): void {
        if (!alwaysScroll) {
            return;
        }
        alwaysScroll = false;
        cancelScrollLoop();
    }

    function scheduleScroll(): void {
        if (!alwaysScroll || destroyed) {
            return;
        }
        rafId = requestAnimationFrame(() => {
            if (!alwaysScroll || destroyed) {
                return;
            }
            scrollToBottom();
            if (alwaysScroll && !destroyed) {
                scrollTimeout = setTimeout(scheduleScroll, 250);
            }
        });
    }

    function toggleScroll(): void {
        alwaysScroll = !alwaysScroll;
        if (alwaysScroll) {
            followManuallyDisabled = false;
            scheduleScroll();
        } else {
            followManuallyDisabled = true;
            cancelScrollLoop();
        }
    }

    function stopScroll(): void {
        scrollToBottom();
        alwaysScroll = false;
        cancelScrollLoop();
    }

    function handleScroll(event: Event): void {
        if (isScrolling || destroyed) {
            return;
        }
        const element = event.currentTarget as HTMLElement;
        if (scrollDebounce) {
            clearTimeout(scrollDebounce);
        }
        scrollDebounce = setTimeout(() => {
            if (destroyed) {
                return;
            }
            const distanceFromBottom = element.scrollHeight - element.scrollTop - element.clientHeight;
            if (!alwaysScroll && !followManuallyDisabled && distanceFromBottom <= 10) {
                alwaysScroll = true;
                scheduleScroll();
            }
        }, 150);
    }

    function handleWheel(event: WheelEvent): void {
        if (alwaysScroll && event.deltaY < 0) {
            disableFollow();
        }
    }

    function handleTouchMove(event: TouchEvent): void {
        if (!alwaysScroll) {
            return;
        }
        const currentY = event.touches[0].clientY;
        if (currentY > lastTouchY) {
            disableFollow();
        }
        lastTouchY = currentY;
    }

    function handleKeyScroll(event: KeyboardEvent): void {
        if (alwaysScroll && ['ArrowUp', 'PageUp', 'Home'].includes(event.key)) {
            disableFollow();
        }
    }

    function handleFindShortcut(event: KeyboardEvent): void {
        const isFind = (event.ctrlKey || event.metaKey) && !event.altKey && !event.shiftKey && event.key?.toLowerCase() === 'f';
        if (!isFind || !searchElement) {
            return;
        }
        const active = document.activeElement as HTMLElement | null;
        if (active === searchElement) {
            return;
        }
        if (!logsRoot?.contains(active) && (active?.isContentEditable || active?.matches('input, textarea, select'))) {
            return;
        }
        event.preventDefault();
        searchElement.focus();
        searchElement.select();
    }

    function applyAnswer(body: Answer | null): void {
        for (const item of body?.toasts ?? []) {
            toast(item.type, item.title, item.description ?? '');
        }
        if (body?.deployment) {
            view = body.deployment;
        }
        if (body?.redirect) {
            router.visit(body.redirect);
        }
    }

    // Show::polling(): while the deployment runs, on its events, or every 2 s without Reverb. When it is done, the
    // follow stops after 500 ms (deploymentFinished).
    let polling = false;
    async function poll(): Promise<void> {
        if (polling || !view.running) {
            return;
        }
        polling = true;
        try {
            const next = await requestJson<DeploymentState>(stateUrl);
            if (next && !destroyed) {
                const finished = view.running && !next.running;
                view = next;
                if (finished) {
                    setTimeout(() => !destroyed && stopScroll(), 500);
                }
            }
        } finally {
            polling = false;
        }
    }
    const running = $derived(view.running);
    // The server sends DeploymentLogUpdated at most once per second, so a second read after the last event gets
    // the lines written after it.
    const TRAILING_READ_MS = 1500;
    let trailingRead: ReturnType<typeof setTimeout> | undefined;
    $effect(() => {
        if (!running) {
            return;
        }
        const uuid = untrack(() => view.uuid);
        const stop = livePoll({
            refresh: poll,
            interval: 2000,
            listen: (refresh) => {
                const echo = getEcho();
                if (!echo) {
                    return [];
                }
                // No event sets broadcastAs(): Echo adds its App.Events namespace to the class name.
                const name = `deployment.${uuid}`;
                const listener = () => {
                    refresh();
                    clearTimeout(trailingRead);
                    trailingRead = setTimeout(refresh, TRAILING_READ_MS);
                };
                echo.private(name).listen('DeploymentLogUpdated', listener);
                return [() => echo.leave(name)];
            },
        });
        return () => {
            clearTimeout(trailingRead);
            stop();
        };
    });

    // morph.updated of #logs: the follow keeps the newest line in view.
    $effect(() => {
        void view.lines;
        untrack(() => {
            tick().then(() => {
                if (!destroyed && alwaysScroll) {
                    scrollToBottom();
                }
            });
        });
    });

    async function toggleDebug(): Promise<void> {
        debugLoading = true;
        try {
            applyAnswer(await requestJson<Answer>(view.urls.debug, { method: 'POST' }));
        } finally {
            debugLoading = false;
        }
    }

    async function cancel(): Promise<void> {
        applyAnswer(await requestJson<Answer>(view.urls.cancel, { method: 'POST' }));
    }

    async function forceStart(): Promise<void> {
        applyAnswer(await requestJson<Answer>(view.urls.forceStart, { method: 'POST' }));
    }

    async function deployAnyway(): Promise<void> {
        applyAnswer(await requestJson<Answer>(view.urls.deployAnyway, { method: 'POST' }));
    }

    async function exportLogs(): Promise<string> {
        const body = await requestJson<{ logs: string }>(view.urls.export, { method: 'POST', data: { withTimestamps: showTimestamps, search: searchQuery.trim() } });
        if (!body) {
            throw new Error('export failed');
        }
        return body.logs;
    }

    function saveFile(content: string, name: string): void {
        const url = URL.createObjectURL(new Blob([content], { type: 'text/plain' }));
        const link = document.createElement('a');
        link.href = url;
        link.download = name;
        link.click();
        URL.revokeObjectURL(url);
    }

    const fileTimestamp = (): string => new Date().toISOString().slice(0, 19).replace(/[T:]/g, '-');

    // No await before the copy: iOS accepts the write only during the click.
    function copyLogs(): void {
        if (!navigator.clipboard) {
            toast('error', 'Error', 'Clipboard is not available. Please use HTTPS or localhost.');
            return;
        }
        const text = exportLogs();
        const write = typeof ClipboardItem !== 'undefined' && navigator.clipboard.write
            ? navigator.clipboard.write([new ClipboardItem({ 'text/plain': text.then((value) => new Blob([value], { type: 'text/plain' })) })])
            : text.then((value) => navigator.clipboard.writeText(value));
        write.then(() => toast('success', 'Success', 'Logs copied to clipboard.')).catch(() => toast('error', 'Error', 'Failed to copy logs to clipboard.'));
    }

    async function downloadLogs(): Promise<void> {
        let content = '';
        try {
            content = await exportLogs();
        } catch {
            toast('error', 'Error', 'Failed to prepare logs for export.');
            return;
        }
        if (!content) {
            return;
        }
        saveFile(content + String.fromCharCode(10), `deployment-${view.uuid}-${fileTimestamp()}.txt`);
    }

    async function downloadAllLogs(close: () => void): Promise<void> {
        downloadingAllLogs = true;
        try {
            const body = await requestJson<{ logs: string }>(view.urls.downloadAll, { method: 'POST' });
            if (body?.logs) {
                saveFile(body.logs, `deployment-${view.uuid}-all-logs-${fileTimestamp()}.txt`);
                toast('success', 'Success', 'All logs downloaded.');
            }
        } finally {
            downloadingAllLogs = false;
            close();
        }
    }

    let logsRoot = $state<HTMLDivElement>();
    onMount(() => {
        if (alwaysScroll) {
            scheduleScroll();
        }
    });
    onDestroy(() => {
        destroyed = true;
        alwaysScroll = false;
        cancelScrollLoop();
        clearTimeout(trailingRead);
        clearTimeout(searchTimer);
    });
</script>

<svelte:window onkeydown={handleFindShortcut} />

<!-- A sticky parent is a stacking context: drop it so the fullscreen logs cover the sidebar and topbar. -->
<div bind:this={logsRoot}
    class={['flex h-[calc(100dvh-8rem)] min-h-[32rem] w-full min-w-0 flex-col overflow-hidden xl:h-[32rem] xl:min-h-0 xl:flex-none 2xl:h-[calc(100dvh-10rem)] 2xl:min-h-[32rem]', loading && 'opacity-60', !fullscreen && '2xl:sticky 2xl:top-4']}>
    <div id="screen" class={fullscreen ? 'fullscreen flex flex-col' : 'mt-2 flex flex-1 min-h-0 flex-col overflow-hidden lg:mt-0'}>
        {#if view.hostKeyChangedSourceUrl}
            <Callout type="danger" title="The SSH host key of the Git host changed" class="mb-2 shrink-0">
                The Git host sent an SSH host key that is not the saved or published key. This can be an attack. Ask the
                administrator of the Git host if the key changed. Then fetch the current key, compare its
                fingerprint with the fingerprint from the administrator, and accept it only if they are the same.
                <AppLink href="{view.hostKeyChangedSourceUrl}#ssh-host-keys" class="font-medium underline underline-offset-2">Open SSH host keys</AppLink>
            </Callout>
        {/if}
        <div class={['logs-viewer flex min-h-0 w-full flex-col overflow-hidden bg-white text-neutral-800 dark:bg-log dark:text-neutral-100', fullscreen ? 'h-full' : 'flex-1 rounded-xl border shadow-sm']}>
            <div class="runtime-log-toolbar logs-viewer-toolbar">
                <div class="logs-viewer-toolbar-controls">
                    <div class="logs-viewer-primary">
                        <div class="logs-viewer-actions">
                            {#if view.running}
                                <button title="Follow Logs" class={['logs-viewer-btn', alwaysScroll && 'logs-viewer-btn-active']} onclick={toggleScroll}>
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                        <path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 5v14m4-4l-4 4m-4-4l4 4" />
                                    </svg>
                                </button>
                            {/if}
                            {#if !fullscreen}
                                <button title="Fullscreen" onclick={() => (fullscreen = !fullscreen)} class="logs-viewer-btn">
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                        <g fill="none">
                                            <path d="M24 0v24H0V0h24ZM12.593 23.258l-.011.002l-.071.035l-.02.004l-.014-.004l-.071-.035c-.01-.004-.019-.001-.024.005l-.004.01l-.017.428l.005.02l.01.013l.104.074l.015.004l.012-.004l.104-.074l.012-.016l.004-.017l-.017-.427c-.002-.01-.009-.017-.017-.018Zm.265-.113l-.013.002l-.185.093l-.01.01l-.003.011l.018.43l.005.012l.008.007l.201.093c.012.004.023 0 .029-.008l.004-.014l-.034-.614c-.003-.012-.01-.02-.02-.022Zm-.715.002a.023.023 0 0 0-.027.006l-.006.014l-.034.614c0 .012.007.02.017.024l.015-.002l.201-.093l.01-.008l.004-.011l.017-.43l-.003-.012l-.01-.01l-.184-.092Z" />
                                            <path fill="currentColor" d="M9.793 12.793a1 1 0 0 1 1.497 1.32l-.083.094L6.414 19H9a1 1 0 0 1 .117 1.993L9 21H4a1 1 0 0 1-.993-.883L3 20v-5a1 1 0 0 1 1.993-.117L5 15v2.586l4.793-4.793ZM20 3a1 1 0 0 1 .993.883L21 4v5a1 1 0 0 1-1.993.117L19 9V6.414l-4.793 4.793a1 1 0 0 1-1.497-1.32l.083-.094L17.586 5H15a1 1 0 0 1-.117-1.993L15 3h5Z" />
                                        </g>
                                    </svg>
                                </button>
                            {:else}
                                <button title="Minimize" onclick={() => (fullscreen = !fullscreen)} class="logs-viewer-btn">
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                        <path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 14h4m0 0v4m0-4l-6 6m14-10h-4m0 0V6m0 4l6-6" />
                                    </svg>
                                </button>
                            {/if}
                        </div>
                        {#if !view.imageScanGate?.blocked}
                            <span class="flex shrink-0 items-center gap-1.5 text-xs font-medium text-neutral-600 dark:text-fg-dim">
                                {#if view.status === 'in_progress'}
                                    <Loading compact />
                                {:else}
                                    <span class={['size-2 shrink-0 rounded-full', statusDot]}></span>
                                {/if}
                                {view.statusLabel}
                            </span>
                        {/if}
                        {#if view.imageScanGate}
                            <ImageScanGate class="shrink-0" gate={{ ...view.imageScanGate, vulnerabilitiesUrl, deploymentUrl: null }}
                                showDeployAnyway canDeployAnyway={view.canUpdate} ondeployanyway={deployAnyway} />
                        {/if}
                    </div>
                    <div class="logs-viewer-end">
                        <!-- livewire:project.application.deployment-navbar. The Livewire root is never :empty (Blade
                             leaves whitespace), so it keeps its flex gap; the text node does the same here. -->
                        <div class={['logs-viewer-deployment-actions', !queuedOrRunning && 'hidden']}>
                            {#if !queuedOrRunning}{' '}{/if}
                            {#if queuedOrRunning}
                                <div class="flex flex-wrap items-center justify-end gap-2">
                                    {#if view.status === 'queued'}
                                        <Button class="logs-viewer-deployment-btn" onclick={forceStart}>Force start</Button>
                                    {/if}
                                    <Button isError class="logs-viewer-deployment-btn logs-viewer-cancel-btn" onclick={cancel}><span class="sm:hidden">Cancel</span><span class="hidden sm:inline">Cancel deployment</span></Button>
                                </div>
                            {/if}
                        </div>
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
                                    <button type="button" title="View Options" class="button" aria-haspopup="menu" aria-expanded={open}>
                                        <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
                                            <path stroke-linecap="round" stroke-linejoin="round" d="M10.5 6h9.75M10.5 6a1.5 1.5 0 1 1-3 0m3 0a1.5 1.5 0 1 0-3 0M3.75 6H7.5m3 12h9.75m-9.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-3.75 0H7.5m9-6h3.75m-3.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-9.75 0h9.75" />
                                        </svg>
                                        <span>View</span>
                                        <Reicon name="chevron-down" class={['size-3 transition-transform', open && 'rotate-180']} />
                                    </button>
                                {/snippet}
                                {#snippet children()}
                                    <div>
                                        <p class="runtime-log-menu-label">Display</p>
                                        <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={showTimestamps} onclick={() => (showTimestamps = !showTimestamps)}>
                                            <span class="flex-1 text-left">Timestamps</span>
                                            {#if showTimestamps}<span>✓</span>{/if}
                                        </button>
                                        {#if view.canUpdate}
                                            <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={view.debugEnabled ? 'true' : 'false'} onclick={toggleDebug}>
                                                <span class="flex-1 text-left">Debug logs</span>
                                                {#if debugLoading}
                                                    <Loading compact class="flex" aria-label="Loading debug logs..." />
                                                {:else if view.debugEnabled}
                                                    <span>✓</span>
                                                {/if}
                                            </button>
                                        {/if}
                                    </div>
                                {/snippet}
                            </TableDropdown>
                            <TableDropdown panelClass="runtime-log-menu min-w-52!" role="menu">
                                {#snippet trigger(open)}
                                    <button type="button" title="Copy or Download Logs" class="button" aria-haspopup="menu" aria-expanded={open}>
                                        <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
                                            <path stroke-linecap="round" stroke-linejoin="round" d="M3 16.5v2.25A2.25 2.25 0 0 0 5.25 21h13.5A2.25 2.25 0 0 0 21 18.75V16.5M16.5 12 12 16.5m0 0L7.5 12m4.5 4.5V3" />
                                        </svg>
                                        <span>Export</span>
                                        <Reicon name="chevron-down" class={['size-3 transition-transform', open && 'rotate-180']} />
                                    </button>
                                {/snippet}
                                {#snippet children(close)}
                                    <div>
                                        <p class="px-2 py-1.5 text-xs text-neutral-500 dark:text-fg-dim">Copied and downloaded logs hide secrets.</p>
                                        <button type="button" role="menuitem" class="listbox-option" onclick={() => { copyLogs(); close(); }}>
                                            <span class="flex-1 text-left">Copy visible logs</span>
                                        </button>
                                        <button type="button" role="menuitem" class="listbox-option" onclick={() => { downloadLogs(); close(); }}>
                                            <span class="flex-1 text-left">Download visible logs</span>
                                        </button>
                                        {#if view.canDownloadAllLogs}
                                            <button type="button" role="menuitem" onclick={() => downloadAllLogs(close)} disabled={downloadingAllLogs}
                                                class={['listbox-option', downloadingAllLogs && 'opacity-50 cursor-not-allowed']}>
                                                {#if !downloadingAllLogs}
                                                    <span class="flex-1 text-left">Download full log (with debug)</span>
                                                {:else}
                                                    <span class="flex items-center gap-2">
                                                        <svg class="w-4 h-4 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24">
                                                            <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                                                            <path class="opacity-75" fill="currentColor" d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
                                                        </svg>
                                                        Downloading...
                                                    </span>
                                                {/if}
                                            </button>
                                        {/if}
                                    </div>
                                {/snippet}
                            </TableDropdown>
                        </div>
                        <div class="logs-viewer-meta">
                            <!-- x-show: the span stays in the DOM, so the box is never :empty. -->
                            <span style:display={query ? null : 'none'} class="text-xs text-neutral-500 whitespace-nowrap">{query ? matchCount + ' matches' : ''}</span>
                        </div>
                    </div>
                </div>
            </div>
            <!-- svelte-ignore a11y_no_noninteractive_tabindex -->
            <div id="logsContainer" role="region" aria-label="Deployment logs" bind:this={logsContainer} onscroll={handleScroll} onwheel={handleWheel}
                ontouchstart={(event) => (lastTouchY = event.touches[0].clientY)} ontouchmove={handleTouchMove} onkeydown={handleKeyScroll} tabindex="0"
                class="logs-viewer-viewport flex min-h-40 flex-1 flex-col overflow-y-auto overflow-x-hidden scrollbar">
                <div id="logs" class="flex min-w-0 flex-col font-logs text-[11px] leading-relaxed sm:text-xs">
                    {#if query && matchCount === 0}
                        <div class="py-2 text-neutral-500">
                            No matches found.
                        </div>
                    {/if}
                    {#each shownLines as line, index (index)}
                        <div data-log-line class={[line.command && 'mt-2', 'log-line logs-viewer-line', !line.matches && 'hidden']}>
                            {#if showTimestamps}
                                <span class="logs-viewer-timestamp">{line.timestamp}</span>
                            {/if}
                            <span class={[line.hidden && 'text-success dark:text-warning', line.stderr && 'text-red-500', line.command && 'font-bold', 'logs-viewer-line-text']}>{#each segments(line.text) as part, partIndex (partIndex)}{#if part.match}<span class="log-highlight">{part.text}</span>{:else}{part.text}{/if}{/each}</span>
                        </div>
                    {:else}
                        <span class="mb-2 font-logs text-neutral-400">No logs yet.</span>
                    {/each}
                </div>
            </div>
        </div>
    </div>
</div>
