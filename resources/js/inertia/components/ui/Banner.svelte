<script lang="ts">
    // components/banner.blade.php: a bar at the top of the page that slides down 100 ms after mount.
    import { onMount, type Snippet } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import { easeIn, easeOut } from '@/lib/transitions';

    let { closable = true, children }: { closable?: boolean; children: Snippet } = $props();

    let visible = $state(false);

    onMount(() => {
        const timer = setTimeout(() => (visible = true), 100);
        return () => clearTimeout(timer);
    });

    /** -translate-y-10 <-> translate-y-0. */
    function slideDown(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
        return { duration, easing, css: (t) => `transform: translateY(${(t - 1) * 2.5}rem)` };
    }
</script>

{#if visible}
    <div in:slideDown={{ duration: 200, easing: easeOut }} out:slideDown={{ duration: 100, easing: easeIn }}
        class="relative z-999 w-full py-2 mx-auto duration-100 ease-out shadow-xs border-b border-neutral-200 bg-white text-neutral-700 dark:border-white/[0.06] dark:bg-coolgray-100 dark:text-neutral-200 sm:py-0 sm:h-14">
        <div class="flex items-center justify-between h-full px-3">
            {@render children()}
            {#if closable}
                <!-- svelte-ignore a11y_consider_explicit_label -->
                <button onclick={() => (visible = false)}
                    class="flex items-center shrink-0 translate-x-1 ease-out duration-150 justify-center w-6 h-6 p-1.5 rounded-full text-neutral-500 hover:bg-neutral-100 hover:text-black dark:text-neutral-400 dark:hover:bg-white/[0.07] dark:hover:text-white">
                    <svg xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" stroke-width="1.5"
                        stroke="currentColor" class="w-full h-full">
                        <path stroke-linecap="round" stroke-linejoin="round" d="M6 18L18 6M6 6l12 12" />
                    </svg>
                </button>
            {/if}
        </div>
    </div>
{/if}
