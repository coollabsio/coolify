<script lang="ts">
    // components/table/search.blade.php: a search input with a search icon (a spinner while `loading`) and an
    // optional clear button (`onclear`), shown while the value is not empty.
    import type { ClassValue, HTMLInputAttributes } from 'svelte/elements';
    import Reicon from '@/components/ui/Reicon.svelte';

    export type TableSearchProps = Omit<HTMLInputAttributes, 'type' | 'value' | 'class'> & {
        value?: string;
        placeholder?: string;
        disabled?: boolean;
        /** wire:loading of loading-target: a spinner instead of the search icon. */
        loading?: boolean;
        /** The clear button (clear-action); it shows while the value is not empty. */
        onclear?: () => void;
        class?: ClassValue;
        input?: HTMLInputElement;
    };

    let {
        value = $bindable(''),
        placeholder = 'Search',
        disabled = false,
        loading = false,
        onclear,
        class: className = '',
        input = $bindable(),
        ...rest
    }: TableSearchProps = $props();
</script>

<div class="table-search relative min-w-0 w-full">
    <input bind:this={input} bind:value type="search" {placeholder} aria-label={placeholder} {disabled} {...rest}
        class={['input w-full pl-8!', className]} />
    <div class="pointer-events-none absolute inset-y-0 left-0 flex items-center pl-2.5">
        {#if loading}
            <svg aria-hidden="true" class="size-3.5 animate-spin text-neutral-400 dark:text-fg-dim" fill="none" viewBox="0 0 24 24">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4" />
                <path class="opacity-75" fill="currentColor"
                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z" />
            </svg>
        {:else}
            <Reicon name="search" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
        {/if}
    </div>
    {#if onclear}
        <button style:display={value ? null : 'none'} onclick={onclear} type="button"
            class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
            aria-label="Clear search">
            <Reicon name="x" class="size-3" />
        </button>
    {/if}
</div>
