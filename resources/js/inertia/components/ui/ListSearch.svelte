<script lang="ts">
    // The search input above a list page (the projects, environments, tags, and servers).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { debouncedSearch } from '@/lib/debouncedSearch.svelte';

    let { placeholder, search = $bindable(''), clearIcon = false, onchange }: {
        placeholder: string;
        /** Follows the input 150 ms after the last keystroke. */
        search?: string;
        /** The clear button shows the x icon instead of the × character. */
        clearIcon?: boolean;
        /** Runs at once on each change, for example to go back to the first page. */
        onchange?: () => void;
    } = $props();

    const input = debouncedSearch((value) => (search = value));

    function clear(): void {
        input.clear();
        onchange?.();
    }
</script>

<div class="relative w-full sm:max-w-sm">
    <Reicon name="search"
        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
    <input bind:value={input.text} oninput={() => onchange?.()} type="search" {placeholder}
        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
    <button style:display={search ? null : 'none'} onclick={clear} type="button"
        class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
        aria-label="Clear search">
        {#if clearIcon}
            <Reicon name="x" class="size-3" />
        {:else}
            <span class="text-sm leading-none">×</span>
        {/if}
    </button>
</div>
