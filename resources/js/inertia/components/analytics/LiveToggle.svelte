<script lang="ts">
    // components/live-toggle.blade.php: the "Live" / "Paused" refresh toggle. storageKey keeps the last choice the
    // user clicked per browser; a stored "off" always applies on load, a stored "on" only with restoreLive.
    import { onMount } from 'svelte';

    let { live = $bindable(false), storageKey = null, restoreLive = true, title = 'Turn live refresh on or off', onchange }: {
        live?: boolean;
        storageKey?: string | null;
        restoreLive?: boolean;
        title?: string;
        /** Called after a change by the user or by the stored choice. */
        onchange?: (live: boolean) => void;
    } = $props();

    onMount(() => {
        if (!storageKey) {
            return;
        }
        const stored = localStorage.getItem(storageKey);
        if (stored === '0' && live) {
            live = false;
            onchange?.(false);
        }
        if (stored === '1' && restoreLive && !live) {
            live = true;
            onchange?.(true);
        }
    });

    function toggle(): void {
        live = !live;
        if (storageKey) {
            localStorage.setItem(storageKey, live ? '1' : '0');
        }
        onchange?.(live);
    }
</script>

<div>
    <button type="button" onclick={toggle} aria-pressed={live ? 'true' : 'false'} {title}
        class={['inline-flex h-7 items-center gap-1.5 rounded-md px-2.5 text-[12px] font-medium ring-1 ring-neutral-200 transition-colors dark:ring-white/[0.08]',
            live ? 'bg-white text-black shadow-sm dark:bg-white/[0.09] dark:text-fg' : 'text-neutral-500 hover:text-black dark:text-fg-faint dark:hover:text-fg']}>
        {#if live}
            <span class="relative flex h-1.5 w-1.5 shrink-0" aria-hidden="true">
                <span class="absolute inline-flex h-full w-full rounded-full bg-emerald-500 opacity-75 motion-safe:animate-ping"></span>
                <span class="relative inline-flex h-1.5 w-1.5 rounded-full bg-emerald-500"></span>
            </span>
        {:else}
            <svg class="h-3 w-3 shrink-0" viewBox="0 0 24 24" fill="currentColor" aria-hidden="true">
                <path d="M8 5.5v13a1 1 0 0 0 1.5.86l11-6.5a1 1 0 0 0 0-1.72l-11-6.5A1 1 0 0 0 8 5.5Z" />
            </svg>
        {/if}
        <span>{live ? 'Live' : 'Paused'}</span>
    </button>
</div>
