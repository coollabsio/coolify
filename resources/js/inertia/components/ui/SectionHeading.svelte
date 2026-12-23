<script lang="ts" module>
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';
    export type SectionHeadingProps = {
        title: string;
        subtitle?: string | null;
        href?: string | null;
        actionLabel?: string;
        icon?: string | null;
        class?: ClassValue;
        actions?: Snippet;
        titleAction?: Snippet;
    };
</script>

<script lang="ts">
    // components/section-heading.blade.php: a 14px title, an optional 11px muted subtitle, and an optional
    // action. `href` adds a small "View all" link; `actions` is a right-aligned control. With both, the link
    // sits before the control, otherwise next to the title. `titleAction` is a small control after the title.
    import SectionHeadingLink from './SectionHeadingLink.svelte';

    let { title, subtitle = null, href = null, actionLabel = 'View all', icon = null, class: className = '', actions, titleAction }: SectionHeadingProps = $props();
</script>

<div class={['mb-3 min-w-0', className]}>
    <div class="flex flex-wrap items-center justify-between gap-x-4 gap-y-2">
        <div class="flex min-w-0 items-baseline gap-2">
            <div class="flex min-w-0 items-center gap-1">
                <h2 class="min-w-0 truncate text-[14px]! leading-5! font-semibold! text-black dark:text-fg">
                    {title}
                </h2>
                {@render titleAction?.()}
            </div>
            {#if href && !actions}
                <SectionHeadingLink {href} {actionLabel} {icon} />
            {/if}
        </div>
        {#if actions}
            <div class="ml-auto flex shrink-0 items-center gap-3">
                {#if href}
                    <SectionHeadingLink {href} {actionLabel} {icon} />
                {/if}
                {@render actions()}
            </div>
        {/if}
    </div>
    {#if subtitle}
        <p class="mt-0.5 text-[11px] text-neutral-500 dark:text-fg-faint">{subtitle}</p>
    {/if}
</div>
