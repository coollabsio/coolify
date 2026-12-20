<script lang="ts" module>
    export type StatusBadgeType = 'neutral' | 'success' | 'warning' | 'error' | 'severity-critical' | 'severity-high' | 'severity-medium' | 'severity-low';
</script>

<script lang="ts">
    // components/status-badge.blade.php (as="span"): a colored dot and text, no pill.
    let {
        label = null,
        status = null,
        type = 'neutral',
        size = 'md',
        pulse = false,
        spinning = false,
        class: className = '',
        title = undefined,
        tooltip = null,
        as = 'span',
        onclick = undefined,
    }: {
        label?: string | null;
        status?: string | null;
        type?: StatusBadgeType;
        size?: 'sm' | 'md';
        pulse?: boolean;
        spinning?: boolean;
        class?: string;
        /** The title attribute (a tooltip). */
        title?: string;
        /** The data-tooltip attribute (the icon tooltip). */
        tooltip?: string | null;
        /** as="button" of the Blade component: a hover background outside the box, and `onclick`. */
        as?: 'span' | 'button';
        onclick?: (event: MouseEvent) => void;
    } = $props();

    const dotClasses: Record<StatusBadgeType, string> = {
        neutral: 'bg-neutral-400 dark:bg-neutral-500',
        success: 'bg-emerald-500',
        warning: 'bg-warning',
        error: 'bg-red-500',
        'severity-critical': 'bg-error',
        'severity-high': 'bg-severity-high',
        'severity-medium': 'bg-severity-medium',
        'severity-low': 'bg-neutral-400 dark:bg-neutral-500',
    };
    const sizeClasses = { sm: 'gap-1 text-[11px]', md: 'gap-1.5 text-[13px]' };

    const dot = $derived(dotClasses[type] ?? dotClasses.neutral);
    const text = $derived([label, status].filter(Boolean).join(' '));
    const baseClasses = $derived(['inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg', sizeClasses[size]]);
    const interactiveClasses = 'relative isolate before:absolute before:-inset-x-1.5 before:-inset-y-1 before:-z-10 before:rounded-md before:transition-colors hover:before:bg-neutral-100 dark:hover:before:bg-white/[0.07]';
</script>

{#snippet content()}
    {#if spinning}
        <!-- Centered on the dot's box, so icons and labels line up with dot badges. -->
        <span class="relative flex size-1.5 shrink-0 items-center justify-center">
            <svg class="loading-indicator absolute size-3 max-w-none animate-spin text-coollabs dark:text-brand-light" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
            </svg>
        </span>
    {:else}
        <span class="relative flex size-1.5 shrink-0">
            {#if pulse}
                <span class="absolute inline-flex size-full rounded-full opacity-75 motion-safe:animate-ping {dot}"></span>
            {/if}
            <span class="relative inline-flex size-1.5 rounded-full {dot}"></span>
        </span>
    {/if}
    <span class="truncate">{text}</span>
{/snippet}

{#if as === 'button'}
    <button type="button" {title} {onclick} data-tooltip={tooltip ?? undefined} class={[baseClasses, interactiveClasses, className]}>
        {@render content()}
    </button>
{:else}
<span {title} data-tooltip={tooltip ?? undefined} class={['inline-flex max-w-full items-center whitespace-nowrap text-neutral-700 dark:text-fg', sizeClasses[size], className]}>
    {#if spinning}
        <!-- Centered on the dot's box, so icons and labels line up with dot badges. -->
        <span class="relative flex size-1.5 shrink-0 items-center justify-center">
            <svg class="loading-indicator absolute size-3 max-w-none animate-spin text-coollabs dark:text-brand-light" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                <circle class="opacity-25" cx="12" cy="12" r="9" stroke="currentColor" stroke-width="3" />
                <path d="M21 12a9 9 0 0 0-9-9" stroke="currentColor" stroke-width="3" stroke-linecap="round" />
            </svg>
        </span>
    {:else}
        <span class="relative flex size-1.5 shrink-0">
            {#if pulse}
                <span class="absolute inline-flex size-full rounded-full opacity-75 motion-safe:animate-ping {dot}"></span>
            {/if}
            <span class="relative inline-flex size-1.5 rounded-full {dot}"></span>
        </span>
    {/if}
    <span class="truncate">{text}</span>
</span>
{/if}
