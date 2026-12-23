<script lang="ts">
    // livewire/project/application/deployment/index.blade.php (App\Http\Controllers\Web\Resource\DeploymentController
    // index()): the resource layout and the deployment history of the application.
    import DeploymentHistory from '@/components/deployments/DeploymentHistory.svelte';
    import type { DeploymentUrls, HistoryProps } from '@/components/deployments/types';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';

    let { layout, history, urls }: { layout: ResourceLayoutData; history: HistoryProps; urls: DeploymentUrls } = $props();
</script>

<ResourceLayout {layout} sectionClass="application-settings-workspace w-full mt-4 max-w-none lg:mt-0" gridClass="min-w-0 grid gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
    <DeploymentHistory {history} {urls} />
</ResourceLayout>
