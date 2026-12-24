<script lang="ts">
    // livewire/node/logs.blade.php (Livewire\Node\Logs).
    import { untrack } from 'svelte';
    import NodeLayout from '@/components/cluster/NodeLayout.svelte';
    import type { NodeLayoutData } from '@/components/cluster/types';
    import { requestJson } from '@/components/server/api';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { toast } from '@/lib/toast';

    /** NodeServiceLogs::read(). */
    type NodeLogs = {
        events: { timestamp_unix_ms: number; level: string; component: string; message: string; fields: Record<string, string> }[];
        transport: 'flux' | 'ssh' | null;
        truncated: boolean;
        loadError: string | null;
    };

    let { nodeLayout, sources, levels, limits, initial, eventsUrl }: {
        nodeLayout: NodeLayoutData;
        sources: { value: string; label: string }[];
        levels: { value: string; label: string }[];
        limits: { value: number; label: string }[];
        initial: { source: string; limit: number; logs: NodeLogs };
        eventsUrl: string;
    } = $props();

    let source = $state<ListboxValue>(untrack(() => initial.source));
    let limit = $state<ListboxValue>(untrack(() => initial.limit));
    let level = $state<ListboxValue>('all');
    let logs = $state.raw(untrack(() => initial.logs));
    let autoRefresh = $state(false);
    let refreshing = $state(false);
    let request = 0;

    const levelsOfFilter: Record<string, string[]> = { error: ['error'], warn: ['error', 'warn'] };
    const levelClasses: Record<string, string> = {
        error: 'text-red-500',
        warn: 'text-orange-500 dark:text-warning',
        info: 'text-neutral-700 dark:text-fg-dim',
        debug: 'text-neutral-400 dark:text-fg-faint',
        trace: 'text-neutral-400 dark:text-fg-faint',
    };

    const visibleEvents = $derived.by(() => {
        const allowed = levelsOfFilter[String(level)];
        return allowed ? logs.events.filter((event) => allowed.includes(event.level)) : logs.events;
    });
    const summary = $derived.by(() => {
        const count = visibleEvents.length;
        const total = count === logs.events.length ? '' : ` of ${logs.events.length}`;
        return `Showing ${count} ${count === 1 ? 'event' : 'events'}${total}${logs.truncated ? ' (truncated)' : ''}`;
    });

    /** loadLogs(). A newer request makes the answer of an older one void. */
    async function load(): Promise<void> {
        const current = ++request;
        const answer = await requestJson<NodeLogs>(`${eventsUrl}?${new URLSearchParams({ source: String(source), limit: String(limit) })}`);
        if (answer && current === request) {
            logs = answer;
        }
    }

    async function refresh(): Promise<void> {
        refreshing = true;
        await load();
        refreshing = false;
        if (logs.loadError) {
            toast('error', 'Error', logs.loadError);
        }
    }

    // wire:poll.5s="pollLogs". The next read starts only after the last one, which can take longer than 5 seconds.
    $effect(() => {
        if (!autoRefresh) {
            return;
        }
        let polling = false;
        const timer = setInterval(async () => {
            if (polling || document.visibilityState !== 'visible') {
                return;
            }
            polling = true;
            await load();
            polling = false;
        }, 5000);
        return () => clearInterval(timer);
    });

    /** x-init: the list opens at its newest event, and a refresh keeps the scroll position. */
    function scrollToEnd(node: HTMLElement): void {
        node.scrollTop = node.scrollHeight;
    }
</script>

<NodeLayout {nodeLayout} activeMenu="logs">
    <SettingsSection title="Logs" flush
        helper="Recent events from the services that run on this server. Logs are read on demand through Flux. When the server cannot answer through Flux, Coolify reads the system journal over SSH.">
        {#snippet actions()}
            <Button title="Refresh logs" loading={refreshing} onclick={refresh}>
                <Reicon name="refresh" class="size-3.5 {refreshing ? 'animate-spin' : ''}" />
                Refresh
            </Button>
        {/snippet}

        <div class="grid gap-3 border-b border-neutral-200 p-4 sm:grid-cols-3 dark:border-white/[0.08]">
            <Listbox id="source" label="Source" options={sources} bind:value={source} onchange={load} />
            <Listbox id="level" label="Level" options={levels} bind:value={level} />
            <Listbox id="limit" label="Events" options={limits} bind:value={limit} onchange={load} />
        </div>

        <div class="flex flex-wrap items-center justify-between gap-2 border-b border-neutral-200 px-4 py-2 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:text-fg-faint">
            <div class="flex flex-wrap items-center gap-2">
                {#if logs.transport === 'flux'}
                    <StatusBadge status="Via Flux" type="success" />
                {:else if logs.transport === 'ssh'}
                    <StatusBadge status="Via SSH fallback" type="warning" />
                {/if}
                {#if logs.transport}
                    <span>{summary}</span>
                {/if}
            </div>
            <Checkbox id="autoRefresh" label="Auto-refresh every 5 seconds" bind:checked={autoRefresh} onchange={(checked) => checked && load()} />
        </div>

        {#if logs.loadError}
            <div class="p-4"><Callout type="warning" title="Logs are unavailable">{logs.loadError}</Callout></div>
        {:else if visibleEvents.length === 0}
            <div class="p-4">
                <Empty size="sm" title="No log events" description="No events match the selected source and level." iconName="file-content" />
            </div>
        {:else}
            <div use:scrollToEnd class="max-h-[36rem] overflow-auto bg-neutral-50 px-4 py-3 font-mono text-[11px] leading-5 dark:bg-black/30">
                {#each visibleEvents as event, index (index)}
                    <div data-log-level={event.level} class="flex min-w-0 gap-3 whitespace-pre-wrap wrap-anywhere">
                        <time class="shrink-0 text-neutral-500 dark:text-fg-faint" datetime={new Date(event.timestamp_unix_ms).toISOString()}>{new Date(event.timestamp_unix_ms).toLocaleString()}</time>
                        <span class={['w-12 shrink-0 font-semibold uppercase', levelClasses[event.level]]}>{event.level}</span>
                        {#if event.component !== ''}
                            <span class="shrink-0 text-neutral-500 dark:text-fg-faint">{event.component}</span>
                        {/if}
                        <span class="min-w-0 text-black dark:text-fg">{event.message}{#each Object.entries(event.fields) as [name, value] (name)}{' '}<span class="text-neutral-500 dark:text-fg-faint">{name}={value}</span>{/each}</span>
                    </div>
                {/each}
            </div>
        {/if}
    </SettingsSection>
</NodeLayout>
