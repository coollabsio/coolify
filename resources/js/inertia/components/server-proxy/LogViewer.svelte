<script lang="ts">
    // livewire/project/shared/get-logs.blade.php (not collapsible) with the Alpine runtimeLogs data of
    // resources/js/runtime-logs.js: the runtime log viewer of one container. Only the rows in the viewport are
    // rendered. The stream, the line count, and the timestamps are client state here; the Livewire component
    // keeps them in its properties. The reads go to the JSON endpoints in `urls`.
    import { onDestroy, onMount, tick } from 'svelte';
    import {
        Virtualizer,
        elementScroll,
        measureElement,
        observeElementOffset,
        observeElementRect,
    } from '@tanstack/virtual-core';
    import {
        MAX_CLIENT_LOG_LINES,
        STREAM_INTERVAL_MS,
        createTimestampFormatter,
        filterLogLines,
        formatLogDetails,
        highlightSegments,
        isExpandableLog,
        isFindShortcut,
        newLinesSince,
        parseLogLines,
        prefersTextView,
        readLogFilters,
        type LogFilters,
        type LogLevel,
        type LogLine,
    } from '../../../runtime-logs.js';
    import { requestJson } from '@/components/server/api';
    import Loading from '@/components/ui/Loading.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import TableDropdown from '@/components/ui/table/Dropdown.svelte';
    import { toast } from '@/lib/toast';

    let { container, timezone = null, maxLines = 50000, urls, params = {}, timestamps = true, fill = false, canExportRawLogs = false, streamable = true, collapsible = null }: {
        container: string;
        timezone?: string | null;
        maxLines?: number;
        /** `timestamps` (optional): GetLogs::toggleTimestamps(), which remembers the choice for the resource. */
        urls: Record<'logs' | 'copy' | 'download', string> & { timestamps?: string };
        /** Sent with every read: the target of a resource stream (server, container, sources). */
        params?: Record<string, unknown>;
        /** The initial GetLogs::$showTimeStamps. */
        timestamps?: boolean;
        /** GetLogs::$fill: the viewer fills the height of the page (the runtime logs page of a resource). */
        fill?: boolean;
        /** GetLogs::canExportRawLogs(): team admins can turn off "Hide secrets" in the Export menu. */
        canExportRawLogs?: boolean;
        /** False for the Sentinel archive of a removed container (GetLogs::$archiveFile): no stream button. */
        streamable?: boolean;
        /** GetLogs::$collapsible: a settings card with this title around the viewer. A closed card reads its logs when it opens. */
        collapsible?: { title: string; open: boolean } | null;
    } = $props();

    const ESTIMATED_ROW_HEIGHT = 30;
    const ESTIMATED_TEXT_ROW_HEIGHT = 20;
    const levels: { level: LogLevel; label: string; dot: string }[] = [
        { level: 'error', label: 'Error', dot: 'bg-red-500' },
        { level: 'warning', label: 'Warning', dot: 'bg-yellow-500' },
        { level: 'debug', label: 'Debug', dot: 'bg-purple-500' },
        { level: 'info', label: 'Info', dot: 'bg-blue-500' },
    ];

    // Log lines stay in plain arrays outside the reactive state.
    let lines: LogLine[] = [];
    let filtered: LogLine[] = [];
    let lineId = 0;
    const nextId = (): number => ++lineId;
    // svelte-ignore state_referenced_locally
    const formatTimestamp = createTimestampFormatter(timezone);
    let virtualizer: Virtualizer<HTMLDivElement, HTMLDivElement> | null = null;
    let cleanupVirtualizer: (() => void) | null = null;
    let layoutObserver: ResizeObserver | null = null;
    let streamTimer: ReturnType<typeof setInterval> | undefined;
    let scrollDebounce: ReturnType<typeof setTimeout> | undefined;
    let searchDebounce: ReturnType<typeof setTimeout> | undefined;
    let destroyed = false;
    let isScrolling = false;
    let lastTouchY = 0;

    const findShortcutLabel = typeof navigator !== 'undefined' && /Mac|iPhone|iPad/.test(navigator.platform) ? '⌘F' : 'Ctrl+F';
    let numberOfLines = $state<number | null>(100);
    let streamLogs = $state(false);
    let hideSecrets = $state(true);
    // svelte-ignore state_referenced_locally
    let showTimeStamps = $state(timestamps);
    let allLines = $state(false);
    let loadingAll = $state(false);
    let loadingLines = $state(false);
    let loading = $state(false);
    let downloadingAllLogs = $state(false);
    let fullscreen = $state(false);
    let alwaysScroll = $state(false);
    let followManuallyDisabled = false;
    let colorLogs = $state(false);
    let textView = $state(true);
    let logFilters = $state<LogFilters>({ error: true, warning: true, debug: true, info: true });
    let searchQuery = $state('');
    let appliedQuery = $state('');
    let matchCount = $state(0);
    let lineCount = $state(0);
    let expandedLogs = $state<Record<number, boolean>>({});
    let virtualRows = $state<{ key: string | number | bigint; index: number; start: number; line: LogLine }[]>([]);
    let totalSize = $state(0);
    let scrollMargin = $state(0);
    let multipleSources = $state(false);
    // svelte-ignore state_referenced_locally
    let expanded = $state(collapsible?.open ?? true);
    // svelte-ignore state_referenced_locally
    let logsLoaded = expanded;
    /** GetLogs::$logsUnavailable: why the last read had no answer. */
    let unavailable = $state<string | null>(null);

    let root = $state<HTMLDivElement>();
    let viewport = $state<HTMLDivElement>();
    let list = $state<HTMLDivElement>();
    let search = $state<HTMLInputElement>();

    const filtersNarrowed = $derived(Object.values(logFilters).some((value) => !value));

    onMount(() => {
        colorLogs = localStorage.getItem('coolify-color-logs') === 'true';
        textView = prefersTextView(localStorage.getItem('coolify-log-text-view'));
        logFilters = readLogFilters(localStorage.getItem('coolify-log-filters'));
        mountVirtualizer();
        streamTimer = setInterval(() => streamTick(), STREAM_INTERVAL_MS);
        if (expanded) {
            refresh();
        }
    });

    onDestroy(() => {
        destroyed = true;
        clearInterval(streamTimer);
        clearTimeout(scrollDebounce);
        clearTimeout(searchDebounce);
        layoutObserver?.disconnect();
        cleanupVirtualizer?.();
        virtualizer = null;
    });

    function toggleExpanded(): void {
        expanded = !expanded;
        if (expanded && !logsLoaded) {
            logsLoaded = true;
            refresh();
        }
        // The hidden viewer has no size, so measure it again.
        tick().then(() => updateVirtualizer());
    }

    function mountVirtualizer(): void {
        if (destroyed || virtualizer) {
            return;
        }
        virtualizer = new Virtualizer<HTMLDivElement, HTMLDivElement>({
            count: 0,
            getScrollElement: () => viewport ?? null,
            estimateSize: () => (textView ? ESTIMATED_TEXT_ROW_HEIGHT : ESTIMATED_ROW_HEIGHT),
            getItemKey: (index) => filtered[index]?.id ?? index,
            overscan: 12,
            // Follow mode keeps the newest line in view. Otherwise the first line stays at the top.
            anchorTo: 'start',
            observeElementRect,
            observeElementOffset,
            scrollToFn: elementScroll,
            // A row can be measured before its text is laid out. Caching that 0 collapses the top of the list.
            measureElement: (element, entry, instance) => {
                const size = measureElement(element, entry, instance);
                if (size > 0) {
                    return size;
                }
                const index = instance.indexFromElement(element);
                const key = instance.options.getItemKey(index);
                return instance.itemSizeCache.get(key) ?? instance.options.estimateSize(index);
            },
            onChange: () => {
                pinScrollOffset();
                syncRows();
            },
        } as ConstructorParameters<typeof Virtualizer<HTMLDivElement, HTMLDivElement>>[0]);
        cleanupVirtualizer = virtualizer._didMount();
        virtualizer._willUpdate();
        if (window.ResizeObserver) {
            layoutObserver = new ResizeObserver(() => {
                if (measureScrollMargin() !== scrollMargin) {
                    updateVirtualizer();
                }
            });
            if (list) {
                layoutObserver.observe(list);
            }
            if (viewport) {
                layoutObserver.observe(viewport);
            }
        }
        updateVirtualizer();
    }

    function measureScrollMargin(): number {
        if (!list || !viewport || lineCount === 0) {
            return 0;
        }
        const margin = list.getBoundingClientRect().top - viewport.getBoundingClientRect().top + viewport.scrollTop;
        return Number.isFinite(margin) ? Math.max(0, margin) : 0;
    }

    // Keep the virtual offset on the real scroll position while the reader is at the top.
    function pinScrollOffset(): void {
        const instance = virtualizer as unknown as { scrollOffset: number | null; scrollAdjustments: number } | null;
        if (!instance || alwaysScroll || !viewport || viewport.scrollTop !== 0) {
            return;
        }
        if (!instance.scrollOffset && !instance.scrollAdjustments) {
            return;
        }
        instance.scrollOffset = 0;
        instance.scrollAdjustments = 0;
    }

    function updateVirtualizer(): void {
        if (!virtualizer) {
            return;
        }
        pinScrollOffset();
        scrollMargin = measureScrollMargin();
        virtualizer.setOptions({
            ...virtualizer.options,
            count: filtered.length,
            scrollMargin,
            anchorTo: alwaysScroll ? 'end' : 'start',
            // A new function makes the virtualizer recalculate keys after every data change.
            getItemKey: (index) => filtered[index]?.id ?? index,
        } as typeof virtualizer.options);
        virtualizer._willUpdate();
        syncRows();
    }

    function syncRows(): void {
        if (!virtualizer) {
            return;
        }
        virtualRows = virtualizer.getVirtualItems()
            .filter((item) => filtered[item.index])
            .map((item) => ({ key: item.key, index: item.index, start: item.start, line: filtered[item.index] }));
        totalSize = virtualizer.getTotalSize();
    }

    function measureRow(element: HTMLElement, logLine: LogLine | null = null): void {
        const line = element.querySelector('[data-log-line]');
        const message = line?.querySelector('.runtime-log-message');
        if (line && message && !textView) {
            const text = logLine?.text ?? message.textContent ?? '';
            line.toggleAttribute('data-expandable', isExpandableLog(text, message.scrollWidth > message.clientWidth));
        }
        virtualizer?.measureElement(element as HTMLDivElement);
    }

    function measured(element: HTMLElement, logLine: LogLine) {
        tick().then(() => measureRow(element, logLine));
        return {
            update(next: LogLine) {
                tick().then(() => measureRow(element, next));
            },
        };
    }

    async function fetchLogs(data: Record<string, unknown>): Promise<string | null> {
        const body = await requestJson<{ logs: string; lines: number; unavailable?: string | null }>(urls.logs, { method: 'POST', data: { ...params, lines: numberOfLines, ...data } });
        if (!body) {
            return null;
        }
        unavailable = body.unavailable ?? null;
        if (!('since' in data)) {
            numberOfLines = body.lines;
        }
        return body.logs;
    }

    async function refresh(): Promise<void> {
        if (loading) {
            return;
        }
        loading = true;
        try {
            replaceLines(await fetchLogs({}));
        } finally {
            loading = false;
            tick().then(() => updateVirtualizer());
        }
    }

    async function refreshLines(): Promise<void> {
        if (loading) {
            return;
        }
        loadingLines = true;
        try {
            await refresh();
        } finally {
            loadingLines = false;
        }
    }

    async function showAllLogs(): Promise<void> {
        if (loading) {
            return;
        }
        loading = true;
        loadingAll = true;
        try {
            numberOfLines = -1;
            replaceLines(await fetchLogs({ lines: -1 }));
            allLines = true;
        } finally {
            loading = false;
            loadingAll = false;
            tick().then(() => updateVirtualizer());
        }
    }

    // The last timestamp, or the last timestamp of each source when the lines come from several containers.
    function sinceArgument(): string | Record<string, string> | null {
        const bySource: Record<string, string> = {};
        let last: string | null = null;
        let sourced = false;
        for (const line of lines) {
            if (!line.ts) {
                continue;
            }
            last = line.ts;
            if (line.source) {
                sourced = true;
                bySource[line.source] = line.ts;
            }
        }
        if (!sourced) {
            return last;
        }
        return Object.keys(bySource).length > 0 ? bySource : null;
    }

    // GetLogs::toggleTimestamps(): the choice stays when the server cannot save it, like the Livewire toggle.
    async function toggleTimestamps(): Promise<void> {
        const previous = showTimeStamps;
        showTimeStamps = !showTimeStamps;
        if (urls.timestamps) {
            const body = await requestJson<{ timestamps: boolean }>(urls.timestamps, { method: 'POST', data: { timestamps: showTimeStamps, container } });
            if (!body) {
                showTimeStamps = previous;
            }
        }
    }

    async function streamTick(): Promise<void> {
        if (destroyed || loading || document.hidden || !streamLogs || !expanded) {
            return;
        }
        const since = sinceArgument();
        if (!since) {
            await refresh();
            return;
        }
        loading = true;
        try {
            const output = await fetchLogs({ since });
            if (destroyed || !streamLogs || output === null) {
                return;
            }
            appendLines(newLinesSince(lines, parseLogLines(output, nextId)));
        } finally {
            loading = false;
        }
    }

    function replaceLines(output: string | null): void {
        if (destroyed || output === null) {
            return;
        }
        lines = parseLogLines(output, nextId);
        expandedLogs = {};
        applyFilters();
    }

    function appendLines(newLines: LogLine[]): void {
        if (newLines.length === 0) {
            return;
        }
        lines = lines.concat(newLines);
        if (lines.length > MAX_CLIENT_LOG_LINES) {
            lines = lines.slice(lines.length - MAX_CLIENT_LOG_LINES);
        }
        applyFilters();
    }

    function applyFilters(): void {
        filtered = filterLogLines(lines, logFilters, searchQuery);
        appliedQuery = searchQuery.trim();
        matchCount = appliedQuery ? filtered.length : 0;
        lineCount = lines.length;
        multipleSources = new Set(filtered.map((line) => line.source).filter(Boolean)).size > 1;
        // Wait for the list to show so its offset can be measured.
        tick().then(() => {
            updateVirtualizer();
            if (alwaysScroll) {
                scrollToBottom();
            }
        });
    }

    // x-model.debounce.300ms="searchQuery".
    function onSearchInput(event: Event): void {
        const value = (event.currentTarget as HTMLInputElement).value;
        clearTimeout(searchDebounce);
        searchDebounce = setTimeout(() => {
            searchQuery = value;
            applyFilters();
        }, 300);
    }

    function clearSearch(): void {
        clearTimeout(searchDebounce);
        if (search) {
            search.value = '';
        }
        searchQuery = '';
        applyFilters();
    }

    function visibleText(source: LogLine[] = filtered): string {
        const showSource = new Set(source.map((line) => line.source).filter(Boolean)).size > 1;
        return source
            .map((line) => {
                const body = showTimeStamps && line.ts ? `${formatTimestamp(line.ts)} ${line.text}` : line.text;
                return showSource && line.source ? `${line.source} | ${body}` : body;
            })
            .join('\n');
    }

    function toggleLogDetails(id: number, event: MouseEvent | KeyboardEvent): void {
        if (textView || window.getSelection()?.toString()) {
            return;
        }
        if (event instanceof KeyboardEvent) {
            if (!['Enter', ' '].includes(event.key)) {
                return;
            }
            event.preventDefault();
        }
        if (!expandedLogs[id] && !(event.currentTarget as HTMLElement | null)?.hasAttribute('data-expandable')) {
            return;
        }
        expandedLogs[id] = !expandedLogs[id];
    }

    function isLogExpanded(id: number): boolean {
        return !textView && expandedLogs[id] === true;
    }

    function toggleLogFilter(level: LogLevel): void {
        logFilters[level] = !logFilters[level];
        localStorage.setItem('coolify-log-filters', JSON.stringify(logFilters));
        applyFilters();
    }

    function toggleColorLogs(): void {
        colorLogs = !colorLogs;
        localStorage.setItem('coolify-color-logs', String(colorLogs));
    }

    // Plain text lines without columns, row borders, or expandable details.
    function toggleTextView(): void {
        textView = !textView;
        localStorage.setItem('coolify-log-text-view', String(textView));
        tick().then(() => {
            virtualizer?.measure();
            list?.querySelectorAll<HTMLElement>('.runtime-log-virtual-row').forEach((element) => measureRow(element));
            updateVirtualizer();
            if (alwaysScroll) {
                scrollToBottom();
            }
        });
    }

    function downloadText(content: string, filename: string): void {
        const blob = new Blob([content], { type: 'text/plain' });
        const url = URL.createObjectURL(blob);
        const anchor = document.createElement('a');
        anchor.href = url;
        anchor.download = filename;
        anchor.click();
        URL.revokeObjectURL(url);
    }

    function fileTimestamp(): string {
        return new Date().toISOString().slice(0, 19).replace(/[T:]/g, '-');
    }

    async function exportLogs(url: string): Promise<string | null> {
        const body = await requestJson<{ logs: string }>(url, { method: 'POST', data: { ...params, lines: numberOfLines, timestamps: showTimeStamps, hide_secrets: hideSecrets } });
        return body ? body.logs : null;
    }

    // The clipboard write starts in the click (WebKit), with the redacted text from the server later.
    async function copyLogs(close: () => void): Promise<void> {
        close();
        if (!navigator.clipboard) {
            toast('error', 'Error', 'Clipboard is not available. Please use HTTPS or localhost.');
            return;
        }
        const text = exportLogs(urls.copy).then((logs) => {
            if (logs === null) {
                throw new Error('Failed to read logs.');
            }
            return logs.replace(/^([^\t\n]+)\t/gm, '$1 | ');
        });
        try {
            if (typeof ClipboardItem !== 'undefined' && navigator.clipboard.write) {
                await navigator.clipboard.write([new ClipboardItem({ 'text/plain': text.then((value) => new Blob([value], { type: 'text/plain' })) })]);
            } else {
                await navigator.clipboard.writeText(await text);
            }
            toast('success', 'Success', 'Logs copied to clipboard.');
        } catch {
            toast('error', 'Error', 'Failed to copy logs to clipboard.');
        }
    }

    // The browser holds unredacted lines, so fetch the redacted copy and apply the same level and search filters.
    async function downloadLogs(close: () => void): Promise<void> {
        close();
        const logs = await exportLogs(urls.copy);
        if (logs === null) {
            toast('error', 'Error', 'Failed to prepare logs for download.');
            return;
        }
        if (!logs) {
            return;
        }
        let id = 0;
        const exported = filterLogLines(parseLogLines(logs, () => ++id), logFilters, searchQuery);
        downloadText(visibleText(exported) + '\n', `${container}-logs-${fileTimestamp()}.txt`);
    }

    async function downloadAllLogs(close: () => void): Promise<void> {
        downloadingAllLogs = true;
        try {
            const logs = await exportLogs(urls.download);
            if (!logs) {
                return;
            }
            downloadText(logs, `${container}-all-logs-${fileTimestamp()}.txt`);
            toast('success', 'Success', 'All logs downloaded.');
        } finally {
            downloadingAllLogs = false;
            close();
        }
    }

    function makeFullscreen(): void {
        fullscreen = !fullscreen;
        if (!fullscreen) {
            alwaysScroll = false;
        }
    }

    function handleKeyDown(event: KeyboardEvent): void {
        if (event.key === 'Escape' && fullscreen) {
            makeFullscreen();
        }
        if (isFindShortcut(event) && ownsFindShortcut()) {
            event.preventDefault();
            search?.focus();
            search?.select();
        }
    }

    // Focus inside this viewer wins. Otherwise, unless the user types in another field or works in another viewer,
    // the fullscreen viewer or else the first open viewer takes it. A second Ctrl+F in the search field falls through.
    function ownsFindShortcut(): boolean {
        const active = document.activeElement as HTMLElement | null;
        if (!root || !expanded || active === search) {
            return false;
        }
        if (root.contains(active)) {
            return true;
        }
        if (active?.closest('[data-runtime-logs]')) {
            return false;
        }
        if (active?.isContentEditable || active?.matches('input, textarea, select')) {
            return false;
        }
        const target = document.querySelector('[data-runtime-logs="fullscreen"]') ?? document.querySelector('[data-runtime-logs="expanded"]');
        return target === root;
    }

    function scrollToBottom(): void {
        if (destroyed || !virtualizer || filtered.length === 0) {
            return;
        }
        isScrolling = true;
        virtualizer.scrollToIndex(filtered.length - 1, { align: 'end' });
        setTimeout(() => {
            isScrolling = false;
        }, 50);
    }

    function toggleScroll(): void {
        alwaysScroll = !alwaysScroll;
        followManuallyDisabled = !alwaysScroll;
        updateVirtualizer();
        if (alwaysScroll) {
            scrollToBottom();
        }
    }

    function handleWheel(event: WheelEvent): void {
        if (alwaysScroll && event.deltaY < 0) {
            alwaysScroll = false;
        }
    }

    function handleTouchMove(event: TouchEvent): void {
        if (!alwaysScroll) {
            return;
        }
        const currentY = event.touches[0].clientY;
        if (currentY > lastTouchY) {
            alwaysScroll = false;
        }
        lastTouchY = currentY;
    }

    function handleKeyScroll(event: KeyboardEvent): void {
        if (alwaysScroll && ['ArrowUp', 'PageUp', 'Home'].includes(event.key)) {
            alwaysScroll = false;
        }
    }

    function handleScroll(event: Event): void {
        if (isScrolling || destroyed) {
            return;
        }
        clearTimeout(scrollDebounce);
        const element = event.currentTarget as HTMLElement;
        scrollDebounce = setTimeout(() => {
            if (destroyed) {
                return;
            }
            const distanceFromBottom = element.scrollHeight - element.scrollTop - element.clientHeight;
            const overflows = element.scrollHeight - element.clientHeight > 10;
            if (!alwaysScroll && !followManuallyDisabled && overflows && element.scrollTop > 0 && distanceFromBottom <= 10) {
                alwaysScroll = true;
                updateVirtualizer();
            }
        }, 150);
    }

    function onLinesInput(event: Event): void {
        const value = (event.currentTarget as HTMLInputElement).value;
        numberOfLines = value === '' ? null : Number(value);
        allLines = Number(value) === -1;
    }
</script>

<svelte:window onkeydown={handleKeyDown} />

<div class={[fill && 'flex min-h-0 min-w-0 flex-1 flex-col']}>
<div class={['w-full min-w-0', fill && 'runtime-logs-fill flex flex-1 flex-col']}>
    <div id="screen" bind:this={root} data-runtime-logs={fullscreen ? 'fullscreen' : expanded ? 'expanded' : 'collapsed'}
        class={[fill && 'flex min-h-0 flex-1 flex-col', collapsible && 'application-settings-section logs-settings-section']}>
        {#if collapsible}
            <header class={[!expanded && 'is-collapsed']}>
                <div class="min-w-0 py-0.5">
                    <h3 class="min-w-0">
                        <button type="button" class="settings-section-toggle min-w-0 max-w-full" onclick={toggleExpanded} aria-expanded={expanded}>
                            <Reicon name="chevron-down" class={['size-3.5 shrink-0 transition-transform duration-150', expanded ? 'rotate-0' : '-rotate-90']} />
                            <span class="truncate">{collapsible.title}</span>
                        </button>
                    </h3>
                </div>
                {#if streamLogs}
                    <div class="flex min-w-0 max-w-full flex-wrap items-center gap-2">
                        <Loading />
                    </div>
                {/if}
            </header>
            <div class="application-settings-section-body is-flush settings-log-panel" style={expanded ? undefined : 'display: none;'}>
                {@render panel()}
            </div>
        {:else}
            {@render panel()}
        {/if}
    </div>
</div>
</div>

{#snippet panel()}
        <div class={['runtime-logs-stream', fill ? 'flex min-h-0 w-full flex-1 flex-col' : 'mx-auto w-full', fullscreen ? 'fullscreen flex flex-col !overflow-visible' : 'relative']}
            style={fullscreen ? 'max-height: none !important; height: 100% !important;' : undefined}>
            <div class={['runtime-log-panel', fullscreen ? 'h-full w-full' : fill && 'flex min-h-0 flex-1 flex-col']}>
                <div class="runtime-log-toolbar logs-viewer-toolbar">
                    <div class="logs-viewer-toolbar-controls">
                        <div class="logs-viewer-actions">
                            {#if streamable}
                            <button onclick={() => (streamLogs = !streamLogs)} title={streamLogs ? 'Stop Streaming' : 'Stream Logs'}
                                class={['runtime-log-icon-button', streamLogs && 'runtime-log-icon-button-active']}>
                                {#if streamLogs}
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="currentColor">
                                        <path d="M6 4h4v16H6V4zm8 0h4v16h-4V4z" />
                                    </svg>
                                {:else}
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg" fill="currentColor">
                                        <path d="M8 5v14l11-7L8 5z" />
                                    </svg>
                                {/if}
                            </button>
                            {/if}
                            <button onclick={() => refresh()} title="Refresh Logs" disabled={streamLogs} class="runtime-log-icon-button">
                                <Reicon name="refresh" class="size-3.5" />
                            </button>
                            <button title="Follow Logs" onclick={toggleScroll} class={['runtime-log-icon-button', alwaysScroll && 'runtime-log-icon-button-active']}>
                                <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                    <path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M12 5v14m4-4l-4 4m-4-4l4 4" />
                                </svg>
                            </button>
                            {#if !fullscreen}
                                <button title="Fullscreen" onclick={makeFullscreen} class="runtime-log-icon-button">
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                        <g fill="none">
                                            <path fill="currentColor"
                                                d="M9.793 12.793a1 1 0 0 1 1.497 1.32l-.083.094L6.414 19H9a1 1 0 0 1 .117 1.993L9 21H4a1 1 0 0 1-.993-.883L3 20v-5a1 1 0 0 1 1.993-.117L5 15v2.586l4.793-4.793ZM20 3a1 1 0 0 1 .993.883L21 4v5a1 1 0 0 1-1.993.117L19 9V6.414l-4.793 4.793a1 1 0 0 1-1.497-1.32l.083-.094L17.586 5H15a1 1 0 0 1-.117-1.993L15 3h5Z" />
                                        </g>
                                    </svg>
                                </button>
                            {:else}
                                <button title="Minimize" onclick={makeFullscreen} class="runtime-log-icon-button">
                                    <svg class="size-4" viewBox="0 0 24 24" xmlns="http://www.w3.org/2000/svg">
                                        <path fill="none" stroke="currentColor" stroke-linecap="round" stroke-linejoin="round" stroke-width="2" d="M6 14h4m0 0v4m0-4l-6 6m14-10h-4m0 0V6m0 4l6-6" />
                                    </svg>
                                </button>
                            {/if}
                        </div>
                        <div class="logs-viewer-end runtime-logs-viewer-end">
                            <div class="logs-viewer-meta">
                                <form onsubmit={(event) => { event.preventDefault(); refreshLines(); }} class="logs-viewer-lines runtime-log-lines-group">
                                    <span class="logs-viewer-lines-label relative" aria-busy={loadingLines}>
                                        <span class={loadingLines ? 'invisible' : ''}>Lines</span>
                                        {#if loadingLines}
                                            <Loading compact class="absolute inset-0 text-inherit!" />
                                        {/if}
                                    </span>
                                    <input type="number" value={numberOfLines} oninput={onLinesInput} placeholder="100" min="-1" max={maxLines}
                                        title="Number of lines (max 50,000; use -1 for all)" readonly={streamLogs}
                                        class="input logs-viewer-lines-input" />
                                    <button type="button" onclick={() => showAllLogs()} title="Show all logs"
                                        class={['runtime-log-lines-all relative', allLines && 'runtime-log-lines-all-active']}
                                        aria-pressed={allLines} aria-busy={loadingAll} disabled={streamLogs}>
                                        <span class={loadingAll ? 'invisible' : ''}>All</span>
                                        {#if loadingAll}
                                            <Loading compact class="absolute inset-0 text-inherit!" />
                                        {/if}
                                    </button>
                                </form>
                            </div>
                            <div class="logs-viewer-search relative">
                                <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                                <input type="search" bind:this={search} oninput={onSearchInput} placeholder="Find in logs"
                                    aria-label="Find in logs" aria-keyshortcuts={findShortcutLabel === '⌘F' ? 'Meta+F' : 'Control+F'}
                                    class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
                                {#if !searchQuery}
                                    <kbd aria-hidden="true"
                                        class="pointer-events-none absolute top-1/2 right-2 z-10 -translate-y-1/2 rounded border border-neutral-200 px-1 font-sans text-[10px] leading-4 text-neutral-400 dark:border-white/[0.08] dark:text-fg-faint">{findShortcutLabel}</kbd>
                                {:else}
                                    <button onclick={clearSearch} type="button" aria-label="Clear search"
                                        class="absolute top-1/2 right-2 z-10 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg">
                                        <Reicon name="x" class="size-3" />
                                    </button>
                                {/if}
                            </div>
                            <div class="runtime-log-menus">
                                <TableDropdown panelClass="runtime-log-menu min-w-48! max-h-none!" role="menu">
                                    {#snippet trigger(open)}
                                        <button type="button" title="View Options" class={['button', filtersNarrowed && 'button-highlighted']}
                                            aria-haspopup="menu" aria-expanded={open}>
                                            <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
                                                <path stroke-linecap="round" stroke-linejoin="round"
                                                    d="M10.5 6h9.75M10.5 6a1.5 1.5 0 1 1-3 0m3 0a1.5 1.5 0 1 0-3 0M3.75 6H7.5m3 12h9.75m-9.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-3.75 0H7.5m9-6h3.75m-3.75 0a1.5 1.5 0 0 1-3 0m3 0a1.5 1.5 0 0 0-3 0m-9.75 0h9.75" />
                                            </svg>
                                            <span>View</span>
                                            <Reicon name="chevron-down" class={['size-3 transition-transform', open && 'rotate-180']} />
                                        </button>
                                    {/snippet}
                                    {#snippet children()}
                                        <div>
                                            <p class="runtime-log-menu-label">Display</p>
                                            <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={showTimeStamps}
                                                onclick={toggleTimestamps}>
                                                <span class="flex-1 text-left">Timestamps</span>
                                                {#if showTimeStamps}<span>✓</span>{/if}
                                            </button>
                                            <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={textView} onclick={toggleTextView}>
                                                <span class="flex-1 text-left">Text view</span>
                                                {#if textView}<span>✓</span>{/if}
                                            </button>
                                            <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={colorLogs} onclick={toggleColorLogs}>
                                                <span class="flex-1 text-left">Color by level</span>
                                                {#if colorLogs}<span>✓</span>{/if}
                                            </button>
                                            <p class="runtime-log-menu-label">Log levels</p>
                                            {#each levels as item (item.level)}
                                                <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={logFilters[item.level]}
                                                    onclick={() => toggleLogFilter(item.level)}>
                                                    <span class={['w-2.5 h-2.5 rounded-full', item.dot]}></span>
                                                    <span class="flex-1 text-left">{item.label}</span>
                                                    {#if logFilters[item.level]}<span>✓</span>{/if}
                                                </button>
                                            {/each}
                                        </div>
                                    {/snippet}
                                </TableDropdown>
                                <TableDropdown panelClass="runtime-log-menu min-w-52!" role="menu">
                                    {#snippet trigger(open)}
                                        <button type="button" title="Copy or Download Logs" class="button" aria-haspopup="menu" aria-expanded={open}>
                                            <svg class="size-3.5 shrink-0" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5" stroke="currentColor">
                                                <path stroke-linecap="round" stroke-linejoin="round"
                                                    d="M3 16.5v2.25A2.25 2.25 0 0 0 5.25 21h13.5A2.25 2.25 0 0 0 21 18.75V16.5M16.5 12 12 16.5m0 0L7.5 12m4.5 4.5V3" />
                                            </svg>
                                            <span>Export</span>
                                            <Reicon name="chevron-down" class={['size-3 transition-transform', open && 'rotate-180']} />
                                        </button>
                                    {/snippet}
                                    {#snippet children(close)}
                                        <div>
                                            {#if canExportRawLogs}
                                                <button type="button" class="listbox-option" role="menuitemcheckbox" aria-checked={hideSecrets}
                                                    onclick={() => (hideSecrets = !hideSecrets)}>
                                                    <span class="flex-1 text-left">Hide secrets</span>
                                                    {#if hideSecrets}<span>✓</span>{/if}
                                                </button>
                                            {/if}
                                            {#if hideSecrets}
                                                <p class="px-2 py-1.5 text-xs text-neutral-500 dark:text-fg-dim">Hides environment variable values, credentials, and email addresses. The live view shows the raw output.</p>
                                            {:else}
                                                <p class="px-2 py-1.5 text-xs text-neutral-500 dark:text-fg-dim">Exports the raw output, as the live view shows it.</p>
                                            {/if}
                                            <button type="button" role="menuitem" class="listbox-option" onclick={() => copyLogs(close)}>
                                                <span class="flex-1 text-left">Copy logs</span>
                                            </button>
                                            <button type="button" role="menuitem" class="listbox-option" onclick={() => downloadLogs(close)}>
                                                <span class="flex-1 text-left">Download logs</span>
                                            </button>
                                            <button type="button" role="menuitem" onclick={() => downloadAllLogs(close)} disabled={downloadingAllLogs}
                                                class={['listbox-option', downloadingAllLogs && 'opacity-50 cursor-not-allowed']}>
                                                {#if !downloadingAllLogs}
                                                    <span class="flex-1 text-left">Download all logs</span>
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
                                        </div>
                                    {/snippet}
                                </TableDropdown>
                            </div>
                        </div>
                    </div>
                </div>
                <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_static_element_interactions -->
                <div id="logsContainer" bind:this={viewport} onscroll={handleScroll} onwheel={handleWheel}
                    ontouchstart={(event) => (lastTouchY = event.touches[0].clientY)} ontouchmove={handleTouchMove} onkeydown={handleKeyScroll} tabindex="0"
                    class={['runtime-log-viewport logs-viewer-viewport relative flex min-w-0 w-full flex-col overflow-x-hidden overflow-y-auto scrollbar', fullscreen ? 'flex-1' : fill ? 'min-h-0 flex-1' : 'max-h-[min(40rem,70dvh)] sm:max-h-[40rem]']}>
                    {#if loading && lineCount === 0}
                        <div class="runtime-log-loading" role="status">
                            <Loading compact />
                            <span>Loading logs</span>
                        </div>
                    {/if}
                    {#if !loading && lineCount === 0}
                        <div class="runtime-log-empty" role="status">
                            <div>
                                {#if unavailable}
                                    <p>Logs unavailable</p>
                                    <span>{unavailable}</span>
                                {:else}
                                    <p>No logs yet</p>
                                    <span>Logs will appear here when the container produces output.</span>
                                {/if}
                            </div>
                        </div>
                    {/if}
                    <div id="logs" style={lineCount > 0 ? undefined : 'display: none;'}
                        class={['font-logs max-w-full cursor-default text-[11px] leading-relaxed sm:text-xs', { 'runtime-log-without-time': !showTimeStamps, 'runtime-log-text-view': textView, 'mt-auto': alwaysScroll }]}>
                        {#if !textView}
                            <div class="runtime-log-columns" aria-hidden="true">
                                {#if showTimeStamps}<span>Time</span>{/if}
                                <span>Type</span>
                                <span>Message</span>
                            </div>
                        {/if}
                        <div bind:this={list} class="runtime-log-virtual-list" style="height: {totalSize}px">
                            {#each virtualRows as row (row.key)}
                                <div class="runtime-log-virtual-row" data-index={row.index} style="transform: translateY({row.start - scrollMargin}px)"
                                    use:measured={row.line}>
                                    <!-- svelte-ignore a11y_no_static_element_interactions -->
                                    <div data-log-line role={textView ? undefined : 'button'} tabindex={textView ? undefined : 0} data-log-level={row.line.level}
                                        class={['log-line logs-viewer-line', colorLogs && `log-${row.line.level}`]}
                                        aria-expanded={isLogExpanded(row.line.id)}
                                        onclick={(event) => toggleLogDetails(row.line.id, event)}
                                        onkeydown={(event) => toggleLogDetails(row.line.id, event)}>
                                        {#if showTimeStamps && row.line.ts}
                                            <span class="logs-viewer-timestamp text-gray-500">{formatTimestamp(row.line.ts)}</span>
                                        {/if}
                                        <span data-line-text class="logs-viewer-line-text">{#if multipleSources && row.line.source}<span class="runtime-log-source" style="color: {row.line.sourceColor}">{row.line.source}</span>{/if}<span class="runtime-log-message">{#each highlightSegments(row.line.text, appliedQuery) as segment, segmentIndex (segmentIndex)}<span class={segment.match ? 'log-highlight' : ''}>{segment.text}</span>{/each}</span></span>
                                    </div>
                                    {#if isLogExpanded(row.line.id)}
                                        <pre class="runtime-log-detail" aria-label="Full log entry">{formatLogDetails(row.line.text)}</pre>
                                    {/if}
                                </div>
                            {/each}
                        </div>
                        {#if appliedQuery && matchCount === 0}
                            <div class="px-4 py-2 text-gray-500 dark:text-gray-400">No matches found.</div>
                        {/if}
                    </div>
                </div>
            </div>
        </div>
{/snippet}
