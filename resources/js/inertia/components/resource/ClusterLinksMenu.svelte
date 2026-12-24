<script lang="ts">
    // components/cluster-applications/links.blade.php: the links of a cluster application, or of every service of a
    // stack (the top bar from xl, compact in the status row below xl). The rows come from ClusterResourceLive.
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside, visit } from '@/lib/shell.svelte';
    import type { ClusterLink } from './clusterTypes';

    let { links, isStack, compact = false }: { links: ClusterLink[]; isStack: boolean; compact?: boolean } = $props();

    let open = $state(false);
    let root = $state<HTMLDivElement>();
    const linkItemClasses = 'listbox-option justify-start! gap-2.5!';

    $effect(() => {
        root?.dispatchEvent(new CustomEvent('resource-actions-toggled', { detail: { open }, bubbles: true }));
    });
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

{#snippet row(link: ClusterLink)}
    <span class={[
        'shrink-0 rounded-md px-1.5 py-0.5 text-[10px] font-semibold uppercase tracking-wide ring-1',
        link.muted ? 'bg-neutral-500/10 text-neutral-500 ring-neutral-500/20' : 'bg-success/10 text-success ring-success/20',
    ]}>
        {link.badge}
    </span>
    <span class={['min-w-0 truncate', link.muted && link.href === null && 'text-neutral-500 dark:text-fg-dim']}>{link.text}</span>
    {#if link.service}
        <span class="ml-auto shrink-0 text-xs text-neutral-400 dark:text-fg-faint">{link.service}</span>
    {/if}
{/snippet}

<div bind:this={root} class={compact ? 'static' : 'relative'}>
    <button type="button" onclick={() => (open = !open)} use:clickOutside={() => (open = false)}
        title={isStack ? 'Open stack links' : 'Open cluster application links'}
        class={compact
            ? 'inline-flex h-6 shrink-0 items-center gap-1.5 rounded-full border border-neutral-200 bg-neutral-100 px-2 text-xs font-medium leading-none text-neutral-700 dark:border-white/[0.12] dark:bg-white/[0.07] dark:text-white'
            : 'app-tab shrink-0 gap-1'}>
        <span class="inline-flex items-center gap-2">
            {#if !compact}
                <Reicon name="external-link" class="size-3.5 shrink-0 opacity-70" />
            {/if}
            Links
        </span>
        <span class={['inline-flex transition-transform', open && 'rotate-180']}>
            <Reicon name="chevron-down" class="size-3 opacity-55" />
        </span>
    </button>
    {#if open}
        <div role="menu" class={[
            'listbox-panel top-full! mt-1!',
            compact
                ? 'left-1/2! right-auto! w-[calc(100vw-2rem)]! max-w-md! min-w-0! -translate-x-1/2'
                : 'right-0! left-auto! min-w-72! max-w-96!',
        ]}>
            {#each links as link, index (index)}
                {#if link.href === null}
                    <div class="{linkItemClasses} cursor-default!" aria-disabled={link.muted ? 'true' : undefined}>{@render row(link)}</div>
                {:else if link.external}
                    <a class={linkItemClasses} href={link.href} role="menuitem" target="_blank" rel="noopener noreferrer">{@render row(link)}</a>
                {:else}
                    <a class={linkItemClasses} href={link.href} role="menuitem" use:visit>{@render row(link)}</a>
                {/if}
            {/each}
        </div>
    {/if}
</div>
