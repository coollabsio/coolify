<script lang="ts">
    // components/alpha-badge.blade.php: the "Alpha" pill of the new interface.
    import type { ClassValue } from 'svelte/elements';

    let { class: className = '' }: { class?: ClassValue } = $props();
</script>

<span class={['inline-flex h-[18px] items-center rounded-full bg-coollabs/10 px-1.5 text-[9.5px] font-semibold leading-none text-coollabs ring-1 ring-inset ring-coollabs/25 dark:bg-brand-light/10 dark:text-brand-light dark:ring-brand-light/25', className]}>Alpha</span>
