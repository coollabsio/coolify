<script lang="ts">
    // components/applications/links.blade.php and components/services/links.blade.php: the Links menu of the heading
    // (the top bar from xl, compact in the status row below xl).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import type { ResourceLink } from './types';
    import GitIcon from './GitIcon.svelte';

    let { links, kind, compact = false }: {
        /** Application: the entries, or null for "No links available". Service: the URLs. */
        links: ResourceLink[] | string[] | null | undefined;
        kind: 'application' | 'service';
        compact?: boolean;
    } = $props();

    let open = $state(false);
    let root = $state<HTMLDivElement>();
    let trigger = $state<HTMLButtonElement>();
    // x-anchor.bottom-start.fixed.offset.4 of the compact menu.
    let anchorStyle = $state('');

    const items = $derived<ResourceLink[]>(
        (links ?? []).map((link) => (typeof link === 'string' ? { href: link, label: link, badge: null, git: null } : link)),
    );
    const linkItemClasses = 'listbox-option justify-start! gap-2.5!';

    $effect(() => {
        root?.dispatchEvent(new CustomEvent('resource-actions-toggled', { detail: { open }, bubbles: true }));
    });

    function toggle(): void {
        open = !open;
        if (open && compact && trigger) {
            const rect = trigger.getBoundingClientRect();
            anchorStyle = `position: fixed; left: ${rect.left}px; top: ${rect.bottom + 4}px;`;
        }
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div bind:this={root} class="relative">
    <button type="button" bind:this={trigger} onclick={toggle} use:clickOutside={() => (open = false)}
        title={kind === 'application' ? 'Open application links' : 'Open service links'}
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
        <div role="menu" style={compact ? anchorStyle : undefined}
            class={[
                'listbox-panel',
                kind === 'service' && 'max-h-80! overflow-y-auto!',
                !compact && 'top-full! mt-1! right-0! left-auto! min-w-60! max-w-96!',
                compact && 'w-max! min-w-60! max-w-[min(28rem,calc(100vw-2rem))]!',
            ]}>
            {#each items as link, index (index)}
                <a class={linkItemClasses} target="_blank" href={link.href}>
                    {#if link.git !== null}
                        <GitIcon git={link.git} />
                    {/if}
                    {#if link.badge}
                        <span class={['deployment-badge', link.badge.class]}>{link.badge.text}</span>
                    {/if}
                    <span class="min-w-0 truncate">{link.label}</span>
                </a>
            {:else}
                <div class="listbox-option justify-start! cursor-default!">No links available</div>
            {/each}
        </div>
    {/if}
</div>
