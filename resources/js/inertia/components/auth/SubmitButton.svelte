<script lang="ts">
    // <x-forms.button class="w-full justify-center" type="submit" isHighlighted>
    import type { Snippet } from 'svelte';
    import Button from '@/components/ui/Button.svelte';

    let { disabled = false, children }: { disabled?: boolean; children: Snippet } = $props();
</script>

<Button isHighlighted class="w-full justify-center" type="submit" {disabled}>
    {@render children()}
</Button>
