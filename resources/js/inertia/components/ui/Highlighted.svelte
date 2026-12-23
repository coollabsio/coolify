<script lang="ts">
    // components/highlighted.blade.php: text in the helper color, e.g. the required-field asterisk.
    let { text }: { text: string } = $props();
</script>

<span class="text-helper">{text}</span>
