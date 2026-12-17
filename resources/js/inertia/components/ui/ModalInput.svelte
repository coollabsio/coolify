<script lang="ts" module>
    import type { Snippet } from 'svelte';

    export type ModalInputProps = {
        title?: string;
        subtitle?: string | null;
        buttonTitle?: string;
        isErrorButton?: boolean;
        isHighlightedButton?: boolean;
        disabled?: boolean;
        /** Close on a click on the backdrop. */
        closeOutside?: boolean;
        isFullWidth?: boolean;
        isLarge?: boolean;
        fixedHeight?: boolean;
        /** A click on `content` opens the dialog. */
        contentClicks?: boolean;
        /** See Modal.svelte. */
        focusFirstField?: boolean;
        /** The open state (wireOpen). */
        open?: boolean;
        /** Runs when the dialog closes (closeEvent, default modalClosed). */
        onclose?: () => void;
        /** Replaces the button (content slot). */
        content?: Snippet;
        headerActions?: Snippet;
        footer?: Snippet;
        children: Snippet;
    };
</script>

<script lang="ts">
    // components/modal-input.blade.php: a button (or the content slot) that opens components/ui/Modal.svelte.
    import { untrack } from 'svelte';
    import Button from './Button.svelte';
    import Modal from './Modal.svelte';

    let {
        title = 'Are you sure?',
        subtitle = null,
        buttonTitle = 'Open Modal',
        isErrorButton = false,
        isHighlightedButton = false,
        disabled = false,
        closeOutside = true,
        isFullWidth = false,
        isLarge = false,
        fixedHeight = false,
        contentClicks = true,
        focusFirstField = true,
        open = $bindable(false),
        onclose,
        content,
        headerActions,
        footer,
        children,
    }: ModalInputProps = $props();

    // $watch('modalOpen', value => { if (!value) $wire.dispatch(closeEvent) })
    let wasOpen = untrack(() => open);
    $effect(() => {
        const isOpen = open;
        if (wasOpen && !isOpen) {
            untrack(() => onclose?.());
        }
        wasOpen = isOpen;
    });
</script>

{#snippet button()}
    {#if content}
        {@render content()}
    {:else}
        <Button isError={disabled || isErrorButton} isHighlighted={!disabled && !isErrorButton && isHighlightedButton} {disabled}
            class={isFullWidth ? 'w-full' : ''}>
            {buttonTitle}
        </Button>
    {/if}
{/snippet}

<Modal bind:open {title} {subtitle} {closeOutside} {isFullWidth} {isLarge} {fixedHeight}
    triggerClicks={content ? contentClicks : !disabled} {focusFirstField} trigger={button} {headerActions} {footer}>
    {@render children()}
</Modal>
