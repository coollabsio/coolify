<script lang="ts">
    // HTML from the server that is shared with Livewire, such as a translation with markup. sanitizeHTML() removes
    // scripts, event attributes, and other unsafe markup. Text and markup that Svelte owns use text and snippets.
    import { sanitizeHTML } from '@/lib/sanitize';

    let { html }: { html: string } = $props();
</script>

<!-- eslint-disable-next-line svelte/no-at-html-tags -- sanitized -->
{@html sanitizeHTML(html)}
