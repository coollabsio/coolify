<script lang="ts">
    // The mobile slide-over sidebar of layouts/app.blade.php (shadcn-style sheet).
    import AlphaIndicator from './AlphaIndicator.svelte';
    import NavMenu from './NavMenu.svelte';
    import Version from './Version.svelte';
    import { shell, visit } from '@/lib/shell.svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { easeDrawer, easeIn, easeOut, opacity, slideFromRight } from '@/lib/transitions';

    let dialog = $state<HTMLElement>();

    $effect(() => {
        if (shell.open && dialog) {
            return trapFocus(dialog);
        }
    });
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (shell.open = false)} />

<div class="mobile-sidebar-sheet relative z-[1000] lg:hidden">
    <!-- Scrim: fades in/out -->
    {#if shell.open}
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div class="fixed inset-0 bg-black/50" onclick={() => (shell.open = false)}
            in:opacity={{ duration: 300, easing: easeOut }} out:opacity={{ duration: 200, easing: easeIn }}></div>
    {/if}
    <!-- Panel: slides in from the right (iOS drawer curve), exits faster -->
    <div class={['fixed inset-y-0 right-0 flex', !shell.open && 'pointer-events-none']}>
        {#if shell.open}
            <div bind:this={dialog} role="dialog" aria-modal="true" aria-label="Navigation menu"
                in:slideFromRight={{ duration: 300, easing: easeDrawer }} out:slideFromRight={{ duration: 200, easing: easeIn }}
                class="relative flex h-full w-72 max-w-[85vw] min-w-0 flex-col overflow-hidden rounded-l-2xl border-l border-neutral-200 bg-white shadow-[-8px_0_30px_-6px_rgba(0,0,0,0.18)] dark:border-white/[0.12] dark:bg-panel dark:shadow-[-8px_0_30px_-4px_rgba(0,0,0,0.5)]">
                <div data-mobile-sidebar-brand
                    class="flex h-12 shrink-0 items-center justify-between gap-1.5 border-b border-neutral-200 px-4 dark:border-white/[0.06]">
                    <div class="flex min-w-0 items-baseline gap-1.5">
                        <a href="/" use:visit title="Coolify"
                            class="text-[15px] font-semibold tracking-tight text-black transition-opacity hover:opacity-80 dark:text-white">
                            Coolify
                        </a>
                        <Version class="!text-[10.5px] font-medium text-neutral-400 dark:text-fg-faint !opacity-100 hover:!opacity-100 hover:text-black dark:hover:text-fg" />
                        <AlphaIndicator />
                    </div>
                    <button type="button" onclick={() => (shell.open = false)} aria-label="Close menu"
                        class="-mr-1.5 flex size-8 shrink-0 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black active:scale-95 dark:text-fg-dim dark:hover:bg-white/[0.06] dark:hover:text-fg">
                        <svg class="size-5" fill="none" viewBox="0 0 24 24" stroke-width="1.75" stroke="currentColor" aria-hidden="true">
                            <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
                        </svg>
                    </button>
                </div>
                <div class="flex min-h-0 min-w-0 flex-1 flex-col overflow-y-auto pb-2 scrollbar">
                    <NavMenu />
                </div>
            </div>
        {/if}
    </div>
</div>
