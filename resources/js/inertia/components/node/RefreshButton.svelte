<script lang="ts">
    // The Refresh button of a Node section: reloads the props in `only`, then runs `ondone` (the toast).
    import { router } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { title, only, ondone }: { title: string; only: string[]; ondone: () => void } = $props();
    let loading = $state(false);

    function refresh(): void {
        loading = true;
        router.reload({ only, onSuccess: ondone, onFinish: () => (loading = false) });
    }
</script>

<Button {title} {loading} onclick={refresh}>
    <Reicon name="refresh" class="size-3.5" />
    Refresh
</Button>
