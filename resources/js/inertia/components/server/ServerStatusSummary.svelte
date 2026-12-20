<script lang="ts">
    // components/server/status-summary.blade.php: the server status badge with the server, proxy, and Sentinel rows.
    import type { TransitionConfig } from 'svelte/transition';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside, visit } from '@/lib/shell.svelte';
    import { easeDefault } from '@/lib/transitions';
    import type { ServerLayoutData } from './types';

    let {
        layout,
        canRefresh = false,
        refreshing = false,
        onrefresh,
    }: { layout: ServerLayoutData; canRefresh?: boolean; refreshing?: boolean; onrefresh?: () => void } = $props();

    let open = $state(false);

    const status = $derived(layout.status);
    const serverReady = $derived(status.functional);
    const proxyConfigurationPending = $derived(status.proxySet && status.proxyConfigurationPending);
    const traefikUpdateAvailable = $derived(status.proxySet && status.traefikOutdated);
    const proxyUpdateAvailable = $derived(proxyConfigurationPending || traefikUpdateAvailable);
    const proxyNeedsAttention = $derived(status.proxySet && (status.proxyStatus !== 'running' || proxyUpdateAvailable));
    const proxyTransitioning = $derived(['starting', 'restarting', 'stopping'].includes(status.proxyStatus));
    const proxyStatusLabel = $derived(
        proxyConfigurationPending ? 'Restart required' : traefikUpdateAvailable ? 'Update available' : headline(status.proxyStatus || 'unknown'),
    );
    const sentinelNeedsAttention = $derived(status.showSentinelStatus && status.sentinelStatus === 'out_of_sync');
    const sentinelStatusLabel = $derived(
        status.sentinelStatus === 'waiting' ? 'Waiting for first report' : status.sentinelStatus === 'in_sync' ? 'In sync' : 'Out of sync',
    );
    const summary = $derived<[string, 'success' | 'warning' | 'error']>(
        !serverReady ? ['Unavailable', 'error'] : proxyNeedsAttention || sentinelNeedsAttention ? ['Attention required', 'warning'] : ['Operational', 'success'],
    );

    /** Str::headline(). */
    function headline(value: string): string {
        return value
            .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
            .split(/[\s_-]+/)
            .filter(Boolean)
            .map((word) => word.charAt(0).toUpperCase() + word.slice(1))
            .join(' ');
    }

    /** x-transition.origin.top.left: fade and scale from 95 %, 150 ms in and 75 ms out. */
    function menu(_node: Element, { duration }: { duration: number }): TransitionConfig {
        return { duration, easing: easeDefault, css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top left` };
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div class="relative shrink-0 not-first:ml-1.5" use:clickOutside={() => (open = false)}>
    <button type="button" onclick={() => (open = !open)} aria-expanded={open} aria-haspopup="menu"
        class="inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg gap-1.5 text-[13px] relative isolate before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:before:bg-neutral-100 dark:hover:before:bg-white/[0.07] cursor-pointer">
        <span class={['size-1.5 shrink-0 rounded-full', summary[1] === 'success' && 'bg-success', summary[1] === 'warning' && 'bg-warning', summary[1] === 'error' && 'bg-error']}></span>
        <span class="truncate">{summary[0]}</span>
        <span class={['inline-flex transition-transform', open && 'rotate-180']}>
            <Reicon name="chevron-down" class="size-3 opacity-55" />
        </span>
    </button>

    {#if open}
        <div in:menu={{ duration: 150 }} out:menu={{ duration: 75 }} class="listbox-panel top-8! right-auto! left-0! z-[90]! w-64! min-w-64!" role="menu">
            <div class="flex items-center gap-1 px-3 py-2 text-[11px] font-medium text-neutral-400 dark:text-fg-faint">
                <span>System status</span>
                {#if status.proxySet && canRefresh}
                    <button type="button" onclick={() => onrefresh?.()} disabled={refreshing} aria-label="Refresh status" title="Refresh status"
                        class="inline-flex size-5 items-center justify-center rounded text-neutral-400 hover:bg-neutral-200 hover:text-neutral-700 disabled:cursor-wait dark:text-fg-faint dark:hover:bg-white/10 dark:hover:text-fg">
                        <Reicon name="refresh" class={['size-3', refreshing && 'animate-spin']} />
                    </button>
                {/if}
            </div>
            <a href={layout.urls.show} use:visit class="listbox-option gap-2.5!" onclick={() => (open = false)} role="menuitem">
                <span class={['size-1.5 shrink-0 rounded-full', serverReady ? 'bg-success' : 'bg-error']}></span>
                <span class="flex-1">Server</span>
                <span>{serverReady ? 'Operational' : 'Unavailable'}</span>
            </a>
            {#if status.proxySet}
                <a href={layout.urls.proxy} use:visit class="listbox-option gap-2.5!" onclick={() => (open = false)} role="menuitem">
                    <span class={[
                        'size-1.5 shrink-0 rounded-full',
                        status.proxyStatus === 'running' && !proxyUpdateAvailable && 'bg-success',
                        proxyNeedsAttention && (proxyUpdateAvailable || proxyTransitioning) && 'bg-warning',
                        proxyNeedsAttention && !proxyUpdateAvailable && !proxyTransitioning && 'bg-error',
                    ]}></span>
                    <span class="flex-1">Proxy</span>
                    <span>{proxyStatusLabel}</span>
                </a>
            {/if}
            {#if status.showSentinelStatus}
                <a href={layout.urls.sentinel} use:visit class="listbox-option gap-2.5!" onclick={() => (open = false)} role="menuitem">
                    <span class={[
                        'size-1.5 shrink-0 rounded-full',
                        status.sentinelStatus === 'in_sync' && 'bg-success',
                        status.sentinelStatus === 'waiting' && 'bg-neutral-400 dark:bg-fg-faint',
                        status.sentinelStatus === 'out_of_sync' && 'bg-warning',
                    ]}></span>
                    <span class="flex-1">Sentinel</span>
                    <span>{sentinelStatusLabel}</span>
                </a>
            {/if}
        </div>
    {/if}
</div>
