<script lang="ts">
    // The <details> boxes of livewire/node/onboarding.blade.php.
    import type { Snippet } from 'svelte';
    import type { ClassValue } from 'svelte/elements';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { summary, class: className, children }: { summary: string; class?: ClassValue; children: Snippet } = $props();
</script>

<details class={['group/details rounded-lg border border-neutral-200 dark:border-white/[0.08]', className]}>
    <summary class="flex cursor-pointer list-none items-center gap-1.5 rounded-lg px-3 py-2.5 text-[12px] font-medium text-neutral-600 hover:text-neutral-950 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-coollabs dark:text-fg-dim dark:hover:text-fg dark:focus-visible:outline-brand [&::-webkit-details-marker]:hidden">
        <Reicon name="chevron-down" class="size-3.5 shrink-0 -rotate-90 transition-transform group-open/details:rotate-0" />{summary}
    </summary>
    {@render children()}
</details>
