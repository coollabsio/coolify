<script lang="ts">
    // The search row above a table in a settings section (x-model.debounce.150ms).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { debouncedSearch } from '@/lib/debouncedSearch.svelte';

    let { placeholder, search = $bindable() }: { placeholder: string; search: string } = $props();

    const input = debouncedSearch((value) => (search = value));
</script>

<div class="border-b border-neutral-200 p-3 dark:border-white/[0.08]">
    <div class="relative w-full max-w-sm">
        <Reicon name="search" class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
        <input type="search" {placeholder} bind:value={input.text}
            class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-3! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
    </div>
</div>
