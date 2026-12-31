<script lang="ts">
    // livewire/project/application/deployment/show.blade.php (App\Http\Controllers\Web\Resource\DeploymentController
    // show()): the resource layout, the embedded deployment history, and the logs of one deployment. A row of the
    // history swaps the logs without a page load (Show::selectDeployment()) and replaces the URL.
    import { requestJson } from '@/lib/http';
    import DeploymentHistory from '@/components/deployments/DeploymentHistory.svelte';
    import DeploymentLogs from '@/components/deployments/DeploymentLogs.svelte';
    import type { DeploymentState, DeploymentUrls, HistoryProps } from '@/components/deployments/types';
    import ResourceLayout from '@/components/resource/ResourceLayout.svelte';
    import type { ResourceLayoutData } from '@/components/resource/types';
    import { onPropReload } from '@/lib/propReload';

    let { layout, history, urls, deployment }: { layout: ResourceLayoutData; history: HistoryProps; urls: DeploymentUrls; deployment: DeploymentState } = $props();

    // svelte-ignore state_referenced_locally
    let current = $state<DeploymentState>(deployment);
    let selecting = $state(false);
    // Show::$fullscreen: kept when another deployment is selected.
    let fullscreen = $state(false);

    onPropReload('deployment', () => (current = deployment));

    const stateUrl = (uuid: string): string => urls.deployment.replace('__deployment__', encodeURIComponent(uuid));

    let selectSeq = 0;
    async function select(uuid: string): Promise<void> {
        const seq = ++selectSeq;
        selecting = true;
        try {
            const next = await requestJson<DeploymentState>(stateUrl(uuid));
            if (next && seq === selectSeq && next.uuid === uuid) {
                current = next;
                window.history.replaceState(window.history.state, '', next.url);
            }
        } finally {
            if (seq === selectSeq) {
                selecting = false;
            }
        }
    }
</script>

<ResourceLayout {layout} rootClass="flex min-h-[calc(100dvh-7.5rem)] flex-col"
    sectionClass="application-settings-workspace mt-4 flex min-h-0 w-full max-w-none flex-1 lg:mt-0"
    gridClass="grid min-h-0 min-w-0 flex-1 gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
    <div class="flex min-h-0 min-w-0 flex-col gap-4 xl:h-full xl:pt-px 2xl:grid 2xl:grid-cols-[30rem_minmax(0,1fr)] 2xl:items-start">
        <DeploymentHistory {history} {urls} embedded selectedUuid={current.uuid} onselect={select} />

        {#key current.uuid}
            <DeploymentLogs deployment={current} stateUrl={stateUrl(current.uuid)} vulnerabilitiesUrl={urls.vulnerabilities} bind:fullscreen loading={selecting} />
        {/key}
    </div>
</ResourceLayout>
