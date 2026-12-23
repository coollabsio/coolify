<script lang="ts" module>
    import type { Snippet } from 'svelte';

    export type PopupSmallProps = {
        title?: string | Snippet;
        description?: string | Snippet;
        /** Milliseconds until the popup hides its description (compact). */
        compactAfter?: number | null;
        /** localStorage key that keeps the compact or icon state. */
        compactStorageKey?: string | null;
        /** Removes the other localStorage keys with this prefix (the states of other resources). */
        compactStoragePrefix?: string | null;
        position?: 'bottom-right' | 'top-right';
        /** The icon in the amber square; also the content of the minimized popup. */
        icon?: Snippet;
    };
</script>

<script lang="ts">
    // components/popup-small.blade.php: a small warning in a corner that gets compact after a while and minimizes to its icon.
    import { onMount } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import { alpineFade, easeIn, easeOut } from '@/lib/transitions';
    import Reicon from './Reicon.svelte';

    let {
        title = 'Default title',
        description = 'Default description',
        compactAfter = null,
        compactStorageKey = null,
        compactStoragePrefix = null,
        position = 'bottom-right',
        icon,
    }: PopupSmallProps = $props();

    let visible = $state(false);
    let compact = $state(false);
    let iconOnly = $state(false);

    onMount(() => {
        if (compactStoragePrefix) {
            Object.keys(localStorage)
                .filter((key) => key.startsWith(compactStoragePrefix) && key !== compactStorageKey)
                .forEach((key) => localStorage.removeItem(key));
        }
        const storedState = compactStorageKey ? localStorage.getItem(compactStorageKey) : null;
        iconOnly = storedState === 'icon';
        compact = iconOnly || storedState === 'compact';
        visible = true;

        if (!compact && compactAfter) {
            const timer = setTimeout(() => {
                if (iconOnly) {
                    return;
                }
                compact = true;
                if (compactStorageKey) {
                    localStorage.setItem(compactStorageKey, 'compact');
                }
            }, compactAfter);
            return () => clearTimeout(timer);
        }
    });

    function minimizeToIcon(): void {
        iconOnly = true;
        compact = true;
        if (compactStorageKey) {
            localStorage.setItem(compactStorageKey, 'icon');
        }
    }

    function restore(): void {
        if (!compact && !iconOnly) {
            return;
        }
        iconOnly = false;
        compact = false;
        if (compactStorageKey) {
            localStorage.setItem(compactStorageKey, 'compact');
        }
    }

    /** translate-y-3 opacity-0 <-> translate-y-0 opacity-100. */
    function rise(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
        return { duration, easing, css: (t) => `opacity: ${t}; transform: translateY(${(1 - t) * 0.75}rem)` };
    }
</script>

{#snippet text(value: string | Snippet)}
    {#if typeof value === 'function'}{@render value()}{:else}{value}{/if}
{/snippet}

{#if visible}
    <div in:rise={{ duration: 200, easing: easeOut }} out:rise={{ duration: 150, easing: easeIn }}
        class={['fixed right-4 z-999', position === 'top-right' ? 'top-16' : 'bottom-4']}>
        {#if iconOnly}
            <button type="button" onclick={restore} aria-label="Restore warning" class="surface-popover flex rounded-lg p-2">
                {#if icon}
                    <span class="flex size-7 shrink-0 items-center justify-center rounded-md bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning">
                        {@render icon()}
                    </span>
                {/if}
            </button>
        {:else}
            <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
            <div class={['surface-popover relative flex items-start gap-2.5 rounded-lg p-3 pr-10 w-[calc(100vw-2rem)] max-w-sm', compact && 'cursor-pointer']}
                onclick={restore}>
                {#if icon}
                    <div class="flex size-7 shrink-0 items-center justify-center rounded-md bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning">
                        {@render icon()}
                    </div>
                {/if}
                <div class="min-w-0 flex-1">
                    <h4 class="text-[13px] font-semibold leading-4 text-neutral-950 dark:text-fg">
                        {@render text(title)}
                    </h4>
                    {#if !compact}
                        <div transition:alpineFade class="mt-0.5 text-[11px] leading-4 text-neutral-600 dark:text-fg-dim">
                            {@render text(description)}
                        </div>
                    {/if}
                </div>
                <button type="button" onclick={(event) => { event.stopPropagation(); minimizeToIcon(); }} aria-label="Minimize warning"
                    class="absolute right-2 top-2 flex size-6 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-black/5 hover:text-neutral-700 dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg">
                    <Reicon name="x" class="size-3.5" />
                </button>
            </div>
        {/if}
    </div>
{/if}
