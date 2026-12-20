<script lang="ts">
    // components/attention-mark.blade.php: a yellow "!" on a menu item: the user should do something on that page.
    // Status and severity use their own dots and badges.
    import type { ClassValue } from 'svelte/elements';

    let { label = 'Needs attention', class: className = '' }: { label?: string; class?: ClassValue } = $props();
</script>

<span role="img" aria-label={label} data-tooltip={label}
    class={['ml-auto shrink-0 px-0.5 text-lg leading-none font-black text-warning [text-shadow:0_0_6px_rgb(234_179_8/0.6)]', className]}>!</span>
