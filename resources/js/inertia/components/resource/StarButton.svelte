<script lang="ts">
    // livewire/star-toggle.blade.php: the star of a resource in the top bar (desktop breadcrumb and mobile bar).
    import Reicon from '@/components/ui/Reicon.svelte';

    let { starred, slotKey, onclick }: { starred: boolean; slotKey: string; onclick: () => void } = $props();
</script>

<button type="button" {onclick} data-star={slotKey}
    title={starred ? 'Remove from the dashboard' : 'Add to the dashboard'}
    aria-label={starred ? 'Unstar' : 'Star'} aria-pressed={starred ? 'true' : 'false'}
    class={[
        'flex size-7 shrink-0 items-center justify-center rounded-md transition-colors hover:bg-neutral-100 dark:hover:bg-white/[0.05]',
        starred ? 'text-warning' : 'text-neutral-400 hover:text-black dark:text-fg-faint dark:hover:text-fg',
    ]}>
    <Reicon name={starred ? 'star-filled' : 'star'} />
</button>
