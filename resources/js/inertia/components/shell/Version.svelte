<script lang="ts">
    // components/version.blade.php
    import { shellProps } from '@/lib/shell.svelte';

    let { class: className = '', title }: { class?: string; title?: string } = $props();

    const version = $derived(shellProps().instance.version);
</script>

{#if version.includes('-dev.')}
    <span class={['text-xs opacity-90', className]} {title}>v{version}</span>
{:else}
    <a class={['text-xs cursor-pointer opacity-90 hover:opacity-100 dark:hover:text-white hover:text-black', className]} {title}
        href="https://github.com/coollabsio/coolify/releases/tag/v{version}" target="_blank">
        v{version}
    </a>
{/if}
