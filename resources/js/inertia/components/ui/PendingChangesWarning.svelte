<script lang="ts">
    // The "Changes pending" button of the top bar with its popover (components/configuration-warning.blade.php,
    // components/proxy-configuration-warning.blade.php).
    import type { Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { alpineFade } from '@/lib/transitions';

    let { label, title, children }: {
        label: string;
        title: string;
        /** Below the title. `close` closes the popover. */
        children: Snippet<[close: () => void]>;
    } = $props();

    let open = $state(false);
    const close = (): void => void (open = false);
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && close()} />

<div class="relative" use:clickOutside={close}>
    <button type="button" aria-label={label} title="Changes pending" aria-haspopup="dialog" aria-expanded={open} onclick={() => (open = !open)}
        class="flex h-8 items-center justify-center gap-1.5 rounded-lg px-2 text-amber-700 transition-colors hover:bg-amber-100 dark:text-warning dark:hover:bg-warning/10">
        <Reicon name="alert-triangle" />
        <span class="hidden text-xs font-medium 2xl:inline">Changes pending</span>
    </button>
    {#if open}
        <div transition:alpineFade={{ duration: 150 }} role="dialog"
            class="surface-popover fixed top-14 left-1/2 z-[1100] w-[calc(100vw-2rem)] max-w-sm -translate-x-1/2 rounded-lg p-3 lg:absolute lg:top-full lg:right-0 lg:left-auto lg:mt-2 lg:translate-x-0">
            <div class="flex items-start gap-2.5">
                <span class="flex size-7 shrink-0 items-center justify-center rounded-md bg-amber-100 text-amber-700 dark:bg-warning/10 dark:text-warning">
                    <Reicon name="alert-triangle" />
                </span>
                <div class="min-w-0 flex-1">
                    <p class="text-[13px] leading-4 font-semibold text-neutral-950 dark:text-fg">{title}</p>
                    {@render children(close)}
                </div>
            </div>
        </div>
    {/if}
</div>
