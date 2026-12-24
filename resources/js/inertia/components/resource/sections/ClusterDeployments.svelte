<script lang="ts">
    // livewire/project/cluster-application/partials/{deployments,deployment}.blade.php (Sections\ClusterDeploymentsSection):
    // the deployment history, and beside it from 2xl the log of the selected deployment or build.
    import ClusterDeploymentHistory from '@/components/deployments/ClusterDeploymentHistory.svelte';
    import ClusterDeploymentLogs from '@/components/deployments/ClusterDeploymentLogs.svelte';
    import type { ClusterDeploymentPage, ClusterDeploymentState, ClusterFilterOption } from '@/components/deployments/clusterTypes';
    import type { SectionRefresh, SectionResource } from '../section';

    let { sectionProps, refresh }: {
        resource: SectionResource;
        sectionProps: {
            history: ClusterDeploymentPage;
            filterOptions: { status: ClusterFilterOption[]; server: ClusterFilterOption[] };
            selected: ClusterDeploymentState | null;
            canDeploy: boolean;
            urls: { rollback: string; cancelBuild: string };
        };
        refresh: SectionRefresh;
    } = $props();

    const selected = $derived(sectionProps.selected);
</script>

<!-- One element for the list and the log page, so the history keeps its search and filters when a row opens its log. -->
<div class={selected ? 'flex min-w-0 flex-col gap-4 2xl:grid 2xl:grid-cols-[24rem_minmax(0,1fr)] 2xl:items-start' : 'contents'}>
    <ClusterDeploymentHistory history={sectionProps.history} filterOptions={sectionProps.filterOptions} rollbackUrl={sectionProps.urls.rollback}
        selectedUuid={selected?.uuid ?? null} {refresh} />
    {#if selected}
        <ClusterDeploymentLogs deployment={selected} canDeploy={sectionProps.canDeploy} cancelUrl={sectionProps.urls.cancelBuild} {refresh} />
    {/if}
</div>
