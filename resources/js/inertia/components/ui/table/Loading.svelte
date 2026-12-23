<script lang="ts">
    // components/table/loading.blade.php: an overlay over the table while `loading` (wire:loading.flex), with the
    // spinner of components/loading.blade.php.
    import type { ClassValue } from 'svelte/elements';

    export type TableLoadingProps = { loading: boolean; text?: string; class?: ClassValue };

    let { loading, text = 'Loading records...', class: className = '' }: TableLoadingProps = $props();
</script>

<div class={['table-loading-overlay absolute inset-0 z-30 items-center justify-center bg-white/70 backdrop-blur-[1px] dark:bg-black/20', loading ? 'flex' : 'hidden', className]}>
    <div class="inline-flex items-center justify-center gap-2 text-[13px] text-neutral-500 dark:text-fg-dim [&_.loading-indicator]:size-5"
        role="status" aria-live="polite" aria-label={text}>
        <svg class="loading-indicator size-4 shrink-0 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
            <circle class="opacity-20" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2" />
            <path class="opacity-80" d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="2" stroke-linecap="round" />
        </svg>
    </div>
</div>
