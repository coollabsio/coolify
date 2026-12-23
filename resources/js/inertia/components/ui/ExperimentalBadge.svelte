<script lang="ts">
    // components/experimental-badge.blade.php: marks a page whose feature is not stable yet, in the top right of the
    // page. Sidebar items use ExperimentalIcon (.ai/rules/viewsjs.md).
    import StatusBadge from './StatusBadge.svelte';

    let { class: className = '' }: { class?: string } = $props();
</script>

<StatusBadge status="Experimental" type="warning" class={className} />
