<script lang="ts">
    // The text of a validation message (@error in components/forms/*.blade.php). A message that ends
    // in a URL shows the URL as a "Set them here." link. The caller renders the wrapper element.
    import { splitValidationLink } from '@/lib/validation';

    let { message }: { message: string } = $props();

    const parts = $derived(splitValidationLink(message));
</script>

{#if parts.link}
    {parts.text}
    <a class="font-medium underline" href={parts.link}>Set them here.</a>
{:else}
    {parts.text}
{/if}
