<script lang="ts" module>
    /** App\Support\HtmlSegments: server HTML as text, line breaks, links, and blocks. */
    export type HtmlSegment =
        | { type: 'text'; text: string }
        | { type: 'break' }
        | { type: 'link'; text: string; href: string; contrast: boolean }
        | { type: 'block'; tag: 'div' | 'p' | 'pre'; error: boolean; children: HtmlSegment[] };
</script>

<script lang="ts">
    // Server HTML that the Livewire views show with {!! !!} (validation logs and errors),
    // rendered without {@html}.
    import HtmlSegments from './HtmlSegments.svelte';

    let { segments }: { segments: HtmlSegment[] } = $props();
</script>

{#each segments as segment, index (index)}
    {#if segment.type === 'text'}{segment.text}{:else if segment.type === 'break'}<br />{:else if segment.type === 'link'}<a
            target="_blank"
            rel="noopener noreferrer"
            class={segment.contrast ? 'text-black underline dark:text-white' : 'underline'}
            href={segment.href}>{segment.text}</a
        >{:else}<svelte:element this={segment.tag} class={segment.error ? 'text-error' : undefined}><HtmlSegments segments={segment.children} /></svelte:element>{/if}
{/each}
