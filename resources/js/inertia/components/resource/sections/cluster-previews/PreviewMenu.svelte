<script lang="ts">
    // The Links, Logs, and Actions menus of livewire/project/cluster-application/previews.blade.php: a button and a panel
    // below its right end. The panel scrolls with the page (components/previews/MenuButton.svelte has a fixed one, as v4).
    import type { Snippet } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import { clickOutside } from '@/lib/shell.svelte';
    import { easeDefault } from '@/lib/transitions';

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

    /** x-transition.origin.top.right: fade and scale from 95 %, 150 ms in and 75 ms out. */
    function menuTransition(_node: Element, { duration }: { duration: number }): TransitionConfig {
        return { duration, easing: easeDefault, css: (t) => `opacity: ${t}; transform: scale(${0.95 + 0.05 * t}); transform-origin: top right` };
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && close()} />

<div class="relative" use:clickOutside={close}>
    <button type="button" class="button gap-1.5" {title} onclick={() => (open = !open)} aria-expanded={open} aria-haspopup="menu">
        {@render label(open)}
    </button>
    {#if open}
        <div in:menuTransition={{ duration: 150 }} out:menuTransition={{ duration: 75 }} role="menu"
            class={['listbox-panel top-full! right-0! left-auto! z-[90]! mt-1!', panelClass]}>
            {@render children(close)}
        </div>
    {/if}
</div>
