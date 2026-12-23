<script lang="ts">
    // livewire/project/service/heading.blade.php: the "Actions" menu of a service that misses required environment
    // variables. Its only entry, Deploy, is disabled and links to the environment variables.
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';

    let { id, desktop, href }: { id: string; desktop: boolean; href: string } = $props();

    let open = $state(false);
    let root = $state<HTMLDivElement>();

    $effect(() => {
        if (desktop) {
            root?.dispatchEvent(new CustomEvent('resource-actions-toggled', { detail: { open }, bubbles: true }));
        }
    });
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (open = false)} />

<div bind:this={root} {id} class="relative" use:clickOutside={() => (open = false)}>
    {#if desktop}
        <button type="button" class="button button-highlighted" onclick={() => (open = !open)} aria-expanded={open} aria-haspopup="menu">
            Actions
            <Reicon name="chevron-down" class="size-3 opacity-55" />
        </button>
    {:else}
        <button type="button" class="button gap-1.5" onclick={() => (open = !open)} aria-expanded={open} aria-haspopup="menu">
            <span>Actions</span>
            <span class={['inline-flex transition-transform', open && 'rotate-180']}>
                <Reicon name="chevron-down" class="size-3 opacity-55" />
            </span>
        </button>
    {/if}

    {#if open}
        <div class={desktop ? 'listbox-panel top-full! right-0! left-auto! mt-1! w-64! min-w-0!' : 'listbox-panel right-0! left-auto!'} role="menu">
            <div class="listbox-option cursor-default! justify-start! gap-2.5! text-neutral-400! dark:text-fg-faint!" role="menuitem" aria-disabled="true">
                <Reicon name="play-circle" class="size-3.5 opacity-70" />
                <span>Deploy (<AppLink {href} class="cursor-pointer underline underline-offset-2">missing required env vars</AppLink>)</span>
            </div>
        </div>
    {/if}
</div>
