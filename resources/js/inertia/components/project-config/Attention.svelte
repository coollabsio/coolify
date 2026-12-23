<script lang="ts">
    // components/project-config/attention.blade.php: a coolify.json sync that waits for approval or failed.
    import type { ClassValue } from 'svelte/elements';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import type { ConfigSyncStatus } from './SyncBadge.svelte';

    let { status, href, class: className = '' }: { status: ConfigSyncStatus; href: string; class?: ClassValue } = $props();

    const isError = $derived(status.state === 'failed');
</script>

<div class={[
    'flex items-center gap-3 rounded-lg border px-3 py-2 text-[13px]',
    !isError && 'border-warning/25 bg-warning/[0.07] text-warning-900 dark:border-warning/20 dark:bg-warning/[0.06] dark:text-warning',
    isError && 'border-red-300/60 bg-red-50 text-red-800 dark:border-red-500/20 dark:bg-red-500/[0.07] dark:text-red-300',
    className,
]} role="status">
    <Reicon name={isError ? 'alert-circle' : 'alert-triangle'} class="size-4 shrink-0" />
    <p class="min-w-0 flex-1 truncate" title={status.message ?? undefined}>{status.message ?? ''}</p>
    <AppLink {href} class="inline-flex shrink-0 items-center gap-1 font-semibold underline-offset-2 hover:underline">
        {isError ? 'Open' : 'Review changes'}
        <Reicon name="arrow-right" class="size-3" />
    </AppLink>
</div>
