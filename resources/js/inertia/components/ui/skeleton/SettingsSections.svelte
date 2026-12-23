<script lang="ts">
    // components/skeleton/settings-sections.blade.php: a title bar and a content block per section.
    import type { ClassValue } from 'svelte/elements';
    import Skeleton from '../Skeleton.svelte';

    let { count = 2, label = 'Loading', class: className = '' }: { count?: number; label?: string; class?: ClassValue } = $props();
</script>

<div role="status" class={['flex flex-col gap-6', className]}>
    <span class="sr-only">{label}</span>
    {#each { length: count }, i (i)}
        <section class="application-settings-section" aria-hidden="true">
            <header>
                <Skeleton class={['my-1 h-3 rounded-full', i % 2 === 0 ? 'w-40' : 'w-28']} />
                <Skeleton class="h-7 w-20 rounded-lg" />
            </header>
            <div class="application-settings-section-body">
                <Skeleton class="h-40 w-full rounded-lg" />
            </div>
        </section>
    {/each}
</div>
