<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';

    export type ProcessDialogProps = {
        title: string;
        /** Only the X button closes the dialog (no Escape, no backdrop click). */
        closeWithX?: boolean;
        /** Full screen below the sm breakpoint. */
        mobileFullscreen?: boolean;
        size?: 'md' | 'lg' | 'xl';
        open?: boolean;
        /** Runs when the dialog closes (the processDialogClosed event). */
        onclose?: () => void;
        class?: ClassValue;
        /** The body, for example the activity log. The header shows Running/Finished/Failed from the first
         *  `[data-activity-status="running|finished|failed"]` element inside it (app.css .process-dialog-status). */
        content: Snippet;
        /** Rendered in place (the default slot), for example the button that opens the dialog. */
        children?: Snippet;
    };
</script>

<script lang="ts">
    // components/process-dialog.blade.php: a dialog with a process log and its status next to the title.
    import { untrack } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import { portal } from '@/lib/portal';
    import { trapFocus } from '@/lib/focusTrap';
    import { easeIn, easeOut, opacity } from '@/lib/transitions';
    import Loading from './Loading.svelte';
    import Reicon from './Reicon.svelte';

    let {
        title,
        closeWithX = false,
        mobileFullscreen = false,
        size = 'lg',
        open = $bindable(false),
        onclose,
        class: className = 'contents',
        content,
        children,
    }: ProcessDialogProps = $props();

    const panelWidth = $derived({
        md: 'min-w-0 w-full max-w-2xl sm:min-w-[28rem]',
        xl: 'min-w-0 w-full max-w-5xl sm:min-w-[36rem] lg:min-w-[48rem]',
        lg: 'min-w-0 w-full max-w-4xl sm:min-w-[32rem] lg:min-w-[42rem]',
    }[size] ?? 'min-w-0 w-full max-w-4xl sm:min-w-[32rem] lg:min-w-[42rem]');

    let wasOpen = untrack(() => open);
    $effect(() => {
        const isOpen = open;
        if (wasOpen && !isOpen) {
            untrack(() => onclose?.());
        }
        wasOpen = isOpen;
    });

    /** opacity-0 translate-y-2 sm:scale-95 <-> opacity-100 translate-y-0 sm:scale-100. */
    function panel(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
        const scales = window.matchMedia('(min-width: 640px)').matches;
        return {
            duration,
            easing,
            css: (t) => `opacity: ${t}; transform: translateY(${(1 - t) * 0.5}rem)${scales ? ` scale(${0.95 + 0.05 * t})` : ''}`,
        };
    }

    function trap(node: HTMLElement): { destroy(): void } {
        return { destroy: trapFocus(node) };
    }
</script>

<svelte:window onkeydown={(event) => { if (!closeWithX && event.key === 'Escape') open = false; }} />

<!-- `contents` so a dialog without a trigger leaves no layout box. -->
<div class={className}>
    {@render children?.()}
</div>

{#if open}
    <div use:portal class="relative z-99">
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div onclick={() => { if (!closeWithX) open = false; }}
            in:opacity={{ duration: 150, easing: easeOut }} out:opacity={{ duration: 100, easing: easeIn }}
            class="fixed inset-0 bg-black/50 backdrop-blur-[2px] dark:bg-black/60"></div>
        <div class="fixed inset-0 overflow-y-auto">
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <div onclick={(event) => { if (!closeWithX && event.target === event.currentTarget) open = false; }}
                class={['flex min-h-full items-center justify-center', mobileFullscreen ? 'p-0 sm:p-6' : 'p-4 sm:p-6']}>
                <div use:trap role="dialog" aria-modal="true" aria-label={title}
                    in:panel={{ duration: 150, easing: easeOut }} out:panel={{ duration: 100, easing: easeIn }}
                    class={[
                        'application-settings-section application-settings-form process-dialog relative flex flex-col overflow-hidden',
                        mobileFullscreen && 'process-dialog-mobile-fullscreen',
                        panelWidth,
                        // Fixed shell size so an empty "waiting for process" state does not collapse.
                        'min-h-[min(70dvh,28rem)] h-[min(85dvh,52rem)] max-h-[calc(100dvh-2rem)]',
                    ]}
                    style="box-shadow: 0 0 0 1px var(--coollabs-hairline), var(--shadow-modal)">
                    <header class="flex-nowrap!">
                        <div class="flex min-w-0 flex-1 items-center gap-2">
                            <h3 class="min-w-0 truncate">{title}</h3>
                            <Loading compact class="process-dialog-status process-dialog-status-running text-accent!" />
                            <span class="process-dialog-status process-dialog-status-finished items-center gap-1.5 text-xs text-neutral-500 dark:text-fg-dim" role="status">
                                <span class="size-2 rounded-full bg-success"></span>Finished
                            </span>
                            <span class="process-dialog-status process-dialog-status-failed items-center gap-1.5 text-xs text-neutral-500 dark:text-fg-dim" role="status">
                                <span class="size-2 rounded-full bg-error"></span>Failed
                            </span>
                        </div>
                        <button type="button" onclick={() => (open = false)} aria-label="Close"
                            class="flex size-7 shrink-0 cursor-pointer items-center justify-center rounded-md text-neutral-500 outline-0 transition-colors hover:bg-neutral-100 hover:text-black focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                            <Reicon name="x" class="size-4" />
                        </button>
                    </header>
                    <div class="application-settings-section-body process-dialog-body flex min-h-0 flex-1 flex-col overflow-hidden p-3 sm:p-4">
                        {@render content()}
                    </div>
                </div>
            </div>
        </div>
    </div>
{/if}
