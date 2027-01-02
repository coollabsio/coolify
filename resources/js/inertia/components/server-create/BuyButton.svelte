<script lang="ts">
    // The submit button of the cloud provider forms with the monthly price of the selected server.
    let { price, disabled }: { price: string | null; disabled: boolean } = $props();
</script>

<button type="submit"
    class="button button-highlighted"
    {disabled}>
    Buy and create
    {#if price}
        <span class="opacity-70">· {price}/mo</span>
    {/if}
</button>
