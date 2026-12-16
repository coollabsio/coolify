<script lang="ts">
    // components/table/row-action.blade.php: one item of RowActions. A link (AppLink) when href is set, else a button.
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';
    import AppLink from '@/components/ui/AppLink.svelte';

    export type TableRowActionProps = {
        href?: string | null;
        onclick?: (event: MouseEvent) => void;
        disabled?: boolean;
        class?: ClassValue;
        children: Snippet;
    };

    let { href = null, onclick, disabled = false, class: className = '', children }: TableRowActionProps = $props();
</script>

{#if href}
    <AppLink {href} role="menuitem" {onclick} class={['listbox-option justify-start!', className]}>{@render children()}</AppLink>
{:else}
    <button type="button" role="menuitem" {onclick} {disabled} class={['listbox-option justify-start!', className]}>{@render children()}</button>
{/if}
