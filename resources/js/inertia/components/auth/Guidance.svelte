<script lang="ts">
    // <div class="auth-guidance"> with its info icon.
    import type { Snippet } from 'svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { icon = 'info-circle', children }: { icon?: string; children: Snippet } = $props();
</script>

<div class="auth-guidance">
    <Reicon name={icon} class="mt-0.5 size-4 shrink-0" />
    {@render children()}
</div>
