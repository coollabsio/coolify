<script lang="ts">
    // components/split-action.blade.php: a highlighted main button with a caret that opens a menu of more actions.
    // children (menu items, role="menuitem") gets the close function. While open, it sends the window event
    // `resource-actions-toggled` like the Blade component, which the layout listens to.
    import { anchorMenu } from '@/lib/anchorMenu';
    import type { Snippet } from 'svelte';
    import type { ClassValue, HTMLButtonAttributes } from 'svelte/elements';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { easeDefault, popover } from '@/lib/transitions';

    export type SplitActionProps = {
        id?: string;
        anchored?: boolean;
        class?: ClassValue;
        /** The content of the main button (x-slot:main). */
        main: Snippet;
        /** Attributes of the main button (onclick, disabled, class, ...). */
        mainProps?: HTMLButtonAttributes;
        children?: Snippet<[() => void]>;
        /** The menu is open (bind it to open the menu from the main button, like @click="open = ! open"). */
        open?: boolean;
    };

    let { id, anchored = false, class: className = '', main, mainProps = {}, children: menu, open = $bindable(false) }: SplitActionProps = $props();
    let root = $state<HTMLDivElement>();

    const close = (): void => {
        open = false;
    };

    $effect(() => {
        root?.dispatchEvent(new CustomEvent('resource-actions-toggled', { detail: { open }, bubbles: true }));
    });

    function onWindowClick(event: MouseEvent): void {
        if (open && root && !root.contains(event.target as Node)) {
            open = false;
        }
    }

    const { class: mainClass, ...mainRest } = $derived(mainProps);
</script>

<svelte:window onclick={onWindowClick} onkeydown={(event) => event.key === 'Escape' && close()} />

<div bind:this={root} {id} class={['split-action relative', className]}>
    <button type="button" {...mainRest} class={['split-action-main', mainClass]}>
        {@render main()}
    </button>
    {#if menu}
        <button type="button" class="split-action-caret" onclick={() => (open = !open)} aria-expanded={open}
            aria-haspopup="menu" aria-label="More actions">
            <span class={['inline-flex transition-transform', open && 'rotate-180']}>
                <Reicon name="chevron-down" class="size-3" />
            </span>
        </button>
        {#if open}
            <div in:popover={{ duration: 150, easing: easeDefault }} out:popover={{ duration: 75, easing: easeDefault }}
                style="transform-origin: top;" use:anchorMenu={anchored}
                class={['listbox-panel xl:min-w-60! xl:max-w-96!', anchored ? 'min-w-52!' : 'right-0! left-auto!']} role="menu">
                {@render menu(close)}
            </div>
        {/if}
    {/if}
</div>
