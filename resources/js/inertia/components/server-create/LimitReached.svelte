<script lang="ts">
    // components/limit-reached.blade.php with name="servers".
    import AppLink from '@/components/ui/AppLink.svelte';

    let { subscriptionUrl }: { subscriptionUrl: string } = $props();
</script>

<div class="flex flex-col items-center justify-center h-32">
    <span class="text-xl font-bold dark:text-white">You have reached the limit of servers you can create.</span>
    <span>Please <AppLink class="dark:text-white underline" href={subscriptionUrl}>upgrade your
            subscription</AppLink> to create more
        servers.</span>
</div>
