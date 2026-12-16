<script lang="ts">
    // components/popup.blade.php with the customActions slot: slides up from the bottom 300 ms after mount.
    import { onMount, type Snippet } from 'svelte';
    import type { TransitionConfig } from 'svelte/transition';
    import { easeIn, easeOut } from '@/lib/transitions';

    let { visible = $bindable(false), children }: { visible?: boolean; children: Snippet } = $props();

    onMount(() => {
        const timer = setTimeout(() => (visible = true), 300);
        return () => clearTimeout(timer);
    });

    /** translate-y-full <-> translate-y-0. */
    function slideUp(_node: Element, { duration, easing }: { duration: number; easing: (t: number) => number }): TransitionConfig {
        return { duration, easing, css: (t) => `transform: translateY(${(1 - t) * 100}%)` };
    }
</script>

{#if visible}
    <div in:slideUp={{ duration: 500, easing: easeOut }} out:slideUp={{ duration: 300, easing: easeIn }}
        class="fixed bottom-0 right-0 w-full h-auto duration-300 ease-out sm:px-5 sm:pb-5 w-full z-999">
        {@render children()}
    </div>
{/if}
