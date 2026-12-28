<script lang="ts">
    // components/project-config/readonly-notice.blade.php: the settings of a resource that coolify.json manages are read-only.
    import type { ConfigLink } from '@/components/resource/types';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { configLink, class: className = '' }: { configLink: ConfigLink | null | undefined; class?: string } = $props();
</script>

{#if configLink}
    <p class={['flex items-center gap-1.5 text-[12px] text-neutral-500 dark:text-fg-dim', className]}>
        <Reicon name="file-content" class="size-3.5 shrink-0" />
        Read-only: these settings come from coolify.json{configLink.branch ? ` on ${configLink.branch}` : ''}.
        {#if configLink.url}<AppLink href={configLink.url} class="font-medium text-neutral-700 underline-offset-2 hover:underline dark:text-fg">Open Config as code</AppLink>{/if}
    </p>
{/if}
