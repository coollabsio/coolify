<script lang="ts">
    // The Links, Logs, and Actions menus of a preview in previews.blade.php: a button and a listbox panel below it
    // (x-data="{ open: false }", @click.outside and Escape close it).
    import type { Snippet } from 'svelte';
    import { clickOutside } from '@/lib/shell.svelte';

    let { title, panelClass, label, children }: {
        title: string;
        panelClass: string;
        /** The content of the button. */
        label: Snippet<[boolean]>;
        /** The menu items; call close() after an item ran. */
        children: Snippet<[() => void]>;
    } = $props();

    let open = $state(false);
    const close = (): void => {
        open = false;
    };
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && close()} />

<div class="relative" use:clickOutside={close}>
    <button type="button" class="button gap-1.5" {title} onclick={() => (open = !open)} aria-expanded={open} aria-haspopup="menu">
        {@render label(open)}
    </button>
    {#if open}
        <div class={['listbox-panel top-full! right-0! left-auto! z-[90]! mt-1!', panelClass]} role="menu">
            {@render children(close)}
        </div>
    {/if}
</div>
