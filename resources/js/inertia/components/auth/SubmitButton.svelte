<script lang="ts">
    // <x-forms.button class="w-full justify-center" type="submit" isHighlighted>
    import type { Snippet } from 'svelte';

    // The bare isHighlighted attribute that app.css styles (.button[isHighlighted]).
    const highlighted: Record<string, string> = { isHighlighted: '' };

    let { disabled = false, children }: { disabled?: boolean; children: Snippet } = $props();
</script>

<button {...highlighted} class="button w-full justify-center" type="submit" {disabled}>
    {@render children()}
</button>
