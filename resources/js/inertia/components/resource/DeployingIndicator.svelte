<script lang="ts">
    // components/deploying-indicator.blade.php: shown while a deploy or start runs; a click opens its log.
    import type { ClassValue } from 'svelte/elements';

    let { label = 'Deploying', class: className = '', onclick }: { label?: string; class?: ClassValue; onclick: () => void } = $props();
</script>

<button type="button" {onclick} title="{label}… View the log" aria-label="{label}… View the log"
    class={['inline-flex size-7 shrink-0 items-center justify-center rounded-md text-coollabs transition-colors hover:bg-neutral-100 dark:text-brand-light dark:hover:bg-white/[0.06]', className]}>
    <svg class="size-3.5 animate-spin" viewBox="0 0 24 24" fill="none" aria-hidden="true">
        <circle cx="12" cy="12" r="9" stroke="currentColor" stroke-width="2.5" opacity="0.25" />
        <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="2.5" stroke-linecap="round" />
    </svg>
</button>
