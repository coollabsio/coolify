<script lang="ts">
    // livewire/shared/list-search-controls.blade.php: the search input and the table / grid switch of a list page. The
    // browser remembers the view.
    import CanvasViewToggle from '@/components/projects/CanvasViewToggle.svelte';
    import Search from '@/components/ui/table/Search.svelte';
    import { debouncedSearch } from '@/lib/debouncedSearch.svelte';

    type ViewMode = 'table' | 'grid';

    let { placeholder, search = $bindable(''), viewMode = $bindable('table'), viewModeKey }: {
        placeholder: string;
        /** Follows the input 150 ms after the last keystroke. */
        search?: string;
        viewMode?: ViewMode;
        /** The localStorage key of the view (the Blade page reads the same one). */
        viewModeKey: string;
    } = $props();

    const input = debouncedSearch((value) => (search = value));

    function setViewMode(mode: ViewMode): void {
        viewMode = mode;
        localStorage.setItem(viewModeKey, mode);
    }
</script>

<div class="mb-4 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
    <div class="w-full sm:max-w-sm">
        <Search {placeholder} bind:value={input.text} onclear={input.clear}
            class="h-8! rounded-lg! border-neutral-200! bg-white! py-0! pr-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint" />
    </div>
    <CanvasViewToggle {viewMode} onchange={setViewMode} />
</div>
