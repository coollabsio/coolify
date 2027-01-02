<script lang="ts">
    // The star of the top breadcrumb: a resource or a server on the dashboard.
    import Reicon from '@/components/ui/Reicon.svelte';
    import { requestJson } from '@/lib/http';

    let { starred = $bindable(), url, placement }: { starred: boolean; url: string; placement: 'mobile' | 'desktop' } = $props();

    async function toggle(): Promise<void> {
        const body = await requestJson<{ starred: boolean }>(url, { method: 'POST' });
        if (body) {
            starred = body.starred;
        }
    }
</script>

<button type="button" onclick={toggle} data-star={placement}
    title={starred ? 'Remove from the dashboard' : 'Add to the dashboard'}
    aria-label={starred ? 'Unstar' : 'Star'} aria-pressed={starred ? 'true' : 'false'}
    class={[
        'flex size-7 shrink-0 items-center justify-center rounded-md transition-colors hover:bg-neutral-100 dark:hover:bg-white/[0.05]',
        starred ? 'text-warning' : 'text-neutral-400 hover:text-black dark:text-fg-faint dark:hover:text-fg',
    ]}>
    <Reicon name={starred ? 'star-filled' : 'star'} />
</button>
