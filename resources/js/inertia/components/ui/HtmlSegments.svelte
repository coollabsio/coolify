<script lang="ts" module>
    /** App\Support\HtmlSegments: server HTML as text, line breaks, links, highlights, and blocks. */
    export type HtmlSegment =
        | { type: 'text'; text: string }
        | { type: 'break' }
        | { type: 'link'; text: string; href: string; contrast: boolean }
        | { type: 'highlight'; children: HtmlSegment[] }
        | { type: 'block'; tag: 'div' | 'p' | 'pre'; error: boolean; children: HtmlSegment[] };
</script>

<script lang="ts">
    // Server HTML that the Livewire views show with {!! !!} (validation logs and errors, translations with markup),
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
        >{:else if segment.type === 'highlight'}<span class="text-helper"><HtmlSegments segments={segment.children} /></span
        >{:else}<svelte:element this={segment.tag} class={segment.error ? 'text-error' : undefined}><HtmlSegments segments={segment.children} /></svelte:element>{/if}
{/each}
