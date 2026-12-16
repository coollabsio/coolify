<script lang="ts" module>
    export type CheckpointStatus = 'idle' | 'pending' | 'running' | 'success' | 'error';
</script>

<script lang="ts">
    // components/checkpoint-item.blade.php: a step with a status icon, a title, and a description.
    import Reicon from '@/components/ui/Reicon.svelte';

    let { title, description = null, status = 'idle', icon = null, role }: {
        title: string;
        description?: string | null;
        status?: CheckpointStatus;
        icon?: string | null;
        role?: string;
    } = $props();

    const statusClasses = $derived({
        success: 'border-emerald-500/25 bg-emerald-500/10 text-emerald-600 dark:text-emerald-400',
        error: 'border-red-500/25 bg-red-500/10 text-red-600 dark:text-red-400',
        running: 'border-coollabs/25 bg-coollabs/10 text-coollabs dark:border-brand-light/25 dark:bg-brand/15 dark:text-brand-light',
        pending: 'border-neutral-200 text-neutral-400 dark:border-white/[0.1] dark:text-fg-faint',
        idle: 'border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.035] dark:text-fg-dim',
    }[status]);
    // The icon is the only sign of the status, so it carries the status as its name. An idle icon is decoration.
    const statusLabel = $derived({ success: 'Done', error: 'Failed', running: 'In progress', pending: 'Waiting', idle: null }[status]);
</script>

<div {role} class="flex min-h-14 items-center gap-3 px-4 py-3">
    <span role={statusLabel ? 'img' : undefined} aria-label={statusLabel ?? undefined} aria-hidden={statusLabel ? undefined : 'true'}
        class="flex size-8 shrink-0 items-center justify-center rounded-lg border {statusClasses}">
        {#if status === 'success'}
            <Reicon name="check-circle" class="size-4" />
        {:else if status === 'error'}
            <Reicon name="alert-circle" class="size-4" />
        {:else if status === 'running'}
            <svg class="size-4 animate-spin" xmlns="http://www.w3.org/2000/svg" fill="none" viewBox="0 0 24 24" aria-hidden="true">
                <circle class="opacity-25" cx="12" cy="12" r="10" stroke="currentColor" stroke-width="4"></circle>
                <path class="opacity-75" fill="currentColor"
                    d="M4 12a8 8 0 018-8V0C5.373 0 0 5.373 0 12h4zm2 5.291A7.962 7.962 0 014 12H0c0 3.042 1.135 5.824 3 7.938l3-2.647z"></path>
            </svg>
        {:else if icon}
            <Reicon name={icon} class="size-4" />
        {:else}
            <span class="size-1.5 rounded-full bg-current opacity-50"></span>
        {/if}
    </span>
    <span class="min-w-0">
        <span class="block text-[13px] font-semibold">{title}</span>
        {#if description}
            <span class="mt-0.5 block text-[11px] text-neutral-500 dark:text-fg-faint">{description}</span>
        {/if}
    </span>
</div>
