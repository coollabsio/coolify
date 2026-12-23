<script lang="ts" module>
    /** App\Services\ProjectConfig\ConfigSyncStatus::forEnvironment(). */
    export type ConfigSyncStatus = {
        state: 'paused' | 'waiting_first' | 'synced' | 'applying' | 'waiting' | 'failed';
        tone: 'neutral' | 'success' | 'progress' | 'warning' | 'error';
        label: string;
        needs_attention: boolean;
        message: string | null;
        commit: string | null;
        revision_uuid: string | null;
    };
</script>

<script lang="ts">
    // components/project-config/sync-badge.blade.php: the coolify.json sync state, a link to the
    // "Config as code" page when `href` is set.
    import type { ClassValue } from 'svelte/elements';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    let { status, href = null, size = 'md', class: className = '' }: {
        status: ConfigSyncStatus;
        href?: string | null;
        size?: 'sm' | 'md';
        class?: ClassValue;
    } = $props();

    const type = $derived<StatusBadgeType>((['success', 'warning', 'error'] as const).find((tone) => tone === status.tone) ?? 'neutral');
    const pulse = $derived(status.tone === 'progress');
</script>

{#if href}
    <!-- Ghost hover drawn outside the box, as on clickable status badges. -->
    <AppLink {href} title="coolify.json sync"
        class={['relative isolate inline-flex shrink-0 before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:before:bg-neutral-100 dark:hover:before:bg-white/[0.07]', className]}>
        <Reicon name="file-content" class="mr-1.5 size-3.5 self-center text-neutral-400 dark:text-fg-faint" />
        <StatusBadge {type} {pulse} {size} label={status.label} />
    </AppLink>
{:else}
    <StatusBadge {type} {pulse} {size} label={status.label} class={typeof className === 'string' ? className : ''} />
{/if}
