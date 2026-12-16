<script lang="ts" module>
    /** VulnerabilityMarkers::marker(). */
    export type ImageScanMarkerData = { status: string; text: string; label: string; tooltip: string | null };
</script>

<script lang="ts">
    // components/image-scan/marker.blade.php: a shield icon and a short text for a resource whose image scan needs
    // an update (update_now, error color) or has no fix yet (no_fix, neutral). Other statuses render nothing.
    import Reicon from '@/components/ui/Reicon.svelte';

    let { marker }: { marker: ImageScanMarkerData | null } = $props();

    const iconTones: Record<string, string> = { update_now: 'text-error', no_fix: 'text-neutral-500 dark:text-fg-dim' };
</script>

{#if marker && iconTones[marker.status] && marker.text}
    <span role="img" aria-label={marker.label} data-tooltip={marker.tooltip || undefined} data-tooltip-wrap={marker.tooltip ? '' : undefined}
        class={['inline-flex shrink-0 items-center gap-1 text-xs font-medium leading-none text-neutral-700 dark:text-white', marker.tooltip && 'cursor-help']}>
        <Reicon name="shield-alert" class="size-4 shrink-0 {iconTones[marker.status]}" />
        <span aria-hidden="true">{marker.text}</span>
    </span>
{/if}
