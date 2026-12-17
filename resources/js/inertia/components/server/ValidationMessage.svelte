<script lang="ts" module>
    /** App\Support\HtmlSegments: a server validation message as text, line breaks, links, and blocks. */
    export type ValidationSegment =
        | { type: 'text'; text: string }
        | { type: 'break' }
        | { type: 'link'; text: string; href: string; contrast: boolean }
        | { type: 'block'; tag: 'div' | 'p' | 'pre'; error: boolean; children: ValidationSegment[] };
</script>

<script lang="ts">
    // {!! $server->validation_logs !!} and {!! $error !!} of the Livewire server views, rendered without HTML.
    import ValidationMessage from './ValidationMessage.svelte';

    let { segments }: { segments: ValidationSegment[] } = $props();
</script>

{#each segments as segment, index (index)}
    {#if segment.type === 'text'}{segment.text}{:else if segment.type === 'break'}<br />{:else if segment.type === 'link'}<a
            target="_blank"
            rel="noopener noreferrer"
            class={segment.contrast ? 'text-black underline dark:text-white' : 'underline'}
            href={segment.href}>{segment.text}</a
        >{:else}<svelte:element this={segment.tag} class={segment.error ? 'text-error' : undefined}><ValidationMessage segments={segment.children} /></svelte:element>{/if}
{/each}
