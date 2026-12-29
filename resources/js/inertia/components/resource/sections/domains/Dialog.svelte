<script lang="ts">
    // The hand-written dialogs of domains.blade.php, cloudflare-autoconfigure.blade.php, and
    // dns-provider-management.blade.php: x-teleport to <body>, a dimmed backdrop, the card with a title row and a
    // close button, Escape closes, focus stays inside (x-trap.inert.noscroll).
    import type { Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { trap } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';
    import { dialogCard, easeIn, easeOut } from '@/lib/transitions';

    let {
        open,
        title,
        class: className = 'max-w-2xl',
        backdropCloses = true,
        centered = false,
        headerClass = 'flex-nowrap!',
        onclose,
        children,
    }: {
        open: boolean;
        title: string;
        /** Width classes of the card. */
        class?: string;
        /** A click on the backdrop closes the dialog. */
        backdropCloses?: boolean;
        /** The port warning dialog: the card is centered by the outer flex container. */
        centered?: boolean;
        headerClass?: string;
        onclose: () => void;
        children: Snippet;
    } = $props();

    const uid = $props.id();
    const titleId = `${uid}-title`;
</script>

<svelte:window onkeydown={(event) => open && event.key === 'Escape' && onclose()} />

{#snippet card()}
    <div use:trap role="dialog" aria-modal="true" aria-labelledby={titleId}
        in:dialogCard={{ easing: easeOut }} out:dialogCard={{ easing: easeIn }}
        class="application-settings-form application-settings-section relative {className}"
        style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
        <header class={headerClass}>
            <h3 id={titleId} class={centered ? undefined : 'min-w-0 flex-1 truncate'}>{title}</h3>
            <button type="button" onclick={onclose} class={centered ? 'icon-button' : 'icon-button shrink-0'} aria-label="Close">
                <Reicon name="x" />
            </button>
        </header>
        {@render children()}
    </div>
{/snippet}

{#if open}
    <div class="relative z-40 h-auto w-auto">
        {#if centered}
            <div use:portal class="fixed inset-0 z-99 flex min-h-full items-center justify-center overflow-y-auto p-4">
                <div class="absolute inset-0 bg-black/50 backdrop-blur-[2px]"></div>
                {@render card()}
            </div>
        {:else}
            <div use:portal class="fixed inset-0 z-99 overflow-y-auto">
                <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
                <div class="absolute inset-0 h-full w-full bg-black/50 backdrop-blur-[2px]" onclick={() => backdropCloses && onclose()}></div>
                <div class="relative flex min-h-full items-start justify-center p-4 sm:items-center">
                    {@render card()}
                </div>
            </div>
        {/if}
    </div>
{/if}
