<script lang="ts">
    // components/deprecated-badge.blade.php.
    import type { ClassValue } from 'svelte/elements';

    let { class: className = '' }: { class?: ClassValue } = $props();
</script>

<span class={['inline-flex items-center', className]}>
    <span class="px-2 py-0.5 text-xs font-medium leading-normal rounded-full bg-warning/15 text-warning border border-warning/30">
        Deprecated
    </span>
</span>
