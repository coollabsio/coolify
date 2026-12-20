<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { HTMLButtonAttributes } from 'svelte/elements';

    export type ButtonProps = Omit<HTMLButtonAttributes, 'class' | 'children' | 'disabled'> & {
        disabled?: boolean;
        /** The user may not do this (canGate): disabled with the permission tooltip. */
        authDisabled?: boolean;
        /** Tooltip text; with authDisabled and no text: "You do not have permission to perform this action." */
        tooltip?: string | null;
        /** The primary action (bare isHighlighted attribute). */
        isHighlighted?: boolean;
        /** The destructive action (.button-error). */
        isError?: boolean;
        /** No .button class (noStyle). */
        noStyle?: boolean;
        /**
         * The action runs (wire:loading of the wire:click target): shows the spinner of
         * components/loading-on-button.blade.php, adds .is-loading, and disables the button.
         */
        loading?: boolean;
        /** Blade showLoadingIndicator: false never shows the spinner. */
        showLoadingIndicator?: boolean;
        class?: string | (string | false | null | undefined)[];
        /** The <button> element. */
        element?: HTMLButtonElement;
        children?: Snippet;
    };
</script>

<script lang="ts">
    // components/forms/button.blade.php with components/loading-on-button.blade.php.
    import { portal } from '@/lib/portal';
    import LoadingOnButton from './LoadingOnButton.svelte';
    import { tick } from 'svelte';
    import { fade } from 'svelte/transition';

    let {
        type = 'button',
        disabled = false,
        authDisabled = false,
        tooltip = null,
        isHighlighted = false,
        isError = false,
        noStyle = false,
        loading = false,
        showLoadingIndicator = true,
        class: className = '',
        element = $bindable(),
        children,
        ...rest
    }: ButtonProps = $props();

    // The bare isHighlighted attribute that app.css styles (.button[isHighlighted]).
    const highlighted = $derived<Record<string, string>>(isHighlighted ? { isHighlighted: '' } : {});
    const showsSpinner = $derived(loading && showLoadingIndicator);
    const hasTooltip = $derived(authDisabled || !!tooltip);
    // Blade: a denied canGate sets $disabled too (App\View\Components\Forms\Button).
    const isDisabled = $derived(disabled || authDisabled);
    const tooltipText = $derived(tooltip || 'You do not have permission to perform this action.');
    const tooltipId = $props.id();

    let visible = $state(false);
    let wrapper = $state<HTMLSpanElement>();
    let tip = $state<HTMLDivElement>();
    let timer: ReturnType<typeof setTimeout> | undefined;

    function showTooltip(delay = 0): void {
        // Only explain why a button is unavailable: an enabled button shows no tooltip.
        if (!isDisabled) {
            return;
        }
        clearTimeout(timer);
        timer = setTimeout(async () => {
            visible = true;
            await tick();
            requestAnimationFrame(positionTooltip);
        }, delay);
    }

    function hideTooltip(): void {
        clearTimeout(timer);
        visible = false;
    }

    function positionTooltip(): void {
        if (!tip || !wrapper) {
            return;
        }
        const r = wrapper.getBoundingClientRect();
        const t = tip.getBoundingClientRect();
        let top = r.top - t.height - 6;
        let left = r.left;
        if (top < 4) {
            top = r.bottom + 6;
        }
        if (left + t.width > innerWidth - 8) {
            left = innerWidth - 8 - t.width;
        }
        if (left < 4) {
            left = 4;
        }
        tip.style.top = `${top}px`;
        tip.style.left = `${left}px`;
    }

    function hideOnOutsideClick(event: MouseEvent): void {
        if (visible && wrapper && !wrapper.contains(event.target as Node)) {
            hideTooltip();
        }
    }
</script>

{#snippet button()}
    <button bind:this={element} {...rest} {...highlighted} {type} disabled={isDisabled || loading}
        aria-describedby={hasTooltip ? (visible ? tooltipId : null) : rest['aria-describedby']}
        class={[!noStyle && 'button', !noStyle && isError && 'button-error', className, loading && 'is-loading']}>
        {#if showsSpinner}
            <!-- wire:loading shows the element as inline-block -->
            <LoadingOnButton class="inline-block!" />
        {/if}
        {@render children?.()}
    </button>
{/snippet}

<svelte:document onclick={hideOnOutsideClick} />

{#if hasTooltip}
    <!-- svelte-ignore a11y_no_noninteractive_tabindex, a11y_no_static_element_interactions -->
    <span bind:this={wrapper} class="relative inline-flex" tabindex={isDisabled ? 0 : undefined}
        aria-describedby={isDisabled ? (visible ? tooltipId : null) : undefined}
        onmouseenter={() => showTooltip(300)} onmouseleave={hideTooltip} onfocusin={() => showTooltip()} onfocusout={hideTooltip}>
        {@render button()}
    </span>
    {#if visible}
        <div use:portal bind:this={tip} id={tooltipId} role="tooltip" class="auth-tooltip"
            in:fade={{ duration: 100 }} out:fade={{ duration: 75 }}>
            {tooltipText}
        </div>
    {/if}
{:else}
    {@render button()}
{/if}
