<script lang="ts">
    // components/skeleton/form.blade.php: a label and an input per field, two columns on wide screens.
    import type { ClassValue } from 'svelte/elements';
    import Skeleton from '../Skeleton.svelte';

    let { fields = 4, label = 'Loading', class: className = '' }: { fields?: number; label?: string; class?: ClassValue } = $props();
</script>

<div role="status" class={['grid gap-4 md:grid-cols-2', className]}>
    <span class="sr-only">{label}</span>
    {#each { length: fields }, i (i)}
        <div aria-hidden="true" class="flex flex-col gap-2">
            <Skeleton class={['h-2.5 rounded-full', i % 2 === 0 ? 'w-24' : 'w-32']} />
            <Skeleton class="h-9 w-full rounded-lg" />
        </div>
    {/each}
</div>
