<script lang="ts">
    // The "Add … mount" dialogs of livewire/project/service/storage.blade.php (their own markup, not modal-input):
    // a light backdrop, the settings card, x-trap.inert.noscroll, and the focus on the first input when it opens.
    import type { Snippet } from 'svelte';
    import { trapFocus } from '@/lib/focusTrap';
    import { portal } from '@/lib/portal';

    let { title, open = $bindable(false), children }: { title: string; open?: boolean; children: Snippet } = $props();

    const titleId = $props.id();

    function trap(node: HTMLElement): { destroy(): void } {
        const release = trapFocus(node);
        // After the trap focused its first element (15 ms), like the $watch + $nextTick of the Livewire dialogs.
        const timer = window.setTimeout(() => node.querySelector<HTMLInputElement>('input')?.focus(), 20);

        return {
            destroy() {
                window.clearTimeout(timer);
                release();
            },
        };
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && open && (open = false)} />

{#if open}
    <div use:portal class="fixed top-0 left-0 lg:px-0 px-4 z-99 flex items-center justify-center w-screen h-screen">
        <!-- svelte-ignore a11y_click_events_have_key_events, a11y_no_static_element_interactions -->
        <div onclick={() => (open = false)} class="absolute inset-0 w-full h-full bg-black/20 backdrop-blur-xs"></div>
        <div use:trap role="dialog" aria-modal="true" aria-labelledby={titleId}
            class="application-settings-form application-settings-section relative w-full min-w-full lg:min-w-[36rem] lg:max-w-2xl">
            <header>
                <h3 id={titleId}>{title}</h3>
                <!-- svelte-ignore a11y_consider_explicit_label -->
                <button type="button" onclick={() => (open = false)}
                    class="flex size-7 items-center justify-center rounded-md text-neutral-500 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg">
                    <svg class="w-5 h-5" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5"
                        stroke="currentColor">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
                    </svg>
                </button>
            </header>
            <div class="application-settings-section-body relative flex items-center justify-center w-auto">
                {@render children()}
            </div>
        </div>
    </div>
{/if}
