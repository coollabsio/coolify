<script lang="ts" module>
    export type Severity = 'critical' | 'high' | 'medium' | 'low' | 'unknown';
</script>

<script lang="ts">
    // components/image-scan/severity-badge.blade.php: a status badge in the color of a severity.
    // Props: severity (critical|high|medium|low|unknown; anything else is unknown), count (optional, "3 high").
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    let { severity = 'unknown', count = null, class: className = '' }: {
        severity?: string;
        count?: number | string | null;
        class?: string;
    } = $props();

    const known = $derived((['critical', 'high', 'medium', 'low'].includes(severity) ? severity : 'unknown') as Severity);
    const type = $derived((known === 'unknown' ? 'neutral' : `severity-${known}`) as StatusBadgeType);
    const label = $derived(count === null ? known.charAt(0).toUpperCase() + known.slice(1) : `${count} ${known}`);
</script>

<StatusBadge {type} {label} class={className} />
