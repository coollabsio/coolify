<script lang="ts" module>
    export type SectionHeadingLinkProps = {
        href: string;
        actionLabel?: string;
        icon?: string | null;
    };
</script>

<script lang="ts">
    // components/section-heading-link.blade.php: the small "View all" link of SectionHeading.
    import AppLink from './AppLink.svelte';
    import Reicon from './Reicon.svelte';

    let { href, actionLabel = 'View all', icon = null }: SectionHeadingLinkProps = $props();
</script>

<AppLink {href}
    class="group inline-flex shrink-0 items-center gap-0.5 text-[11px] text-neutral-500 hover:text-black hover:underline dark:text-fg-faint dark:hover:text-fg">
    {actionLabel}
    {#if icon}
        <Reicon name={icon} class="size-3 transition-transform duration-150 ease-out group-hover:translate-x-0.5" />
    {/if}
</AppLink>
