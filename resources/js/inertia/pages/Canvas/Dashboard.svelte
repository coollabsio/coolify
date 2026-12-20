<script lang="ts" module>
    // Full-bleed shell (AppLayout fullBleed) from the first render, so the canvas mounts once.
    export const layout = { fullBleed: true };
</script>

<script lang="ts">
    // livewire/dashboard/canvas.blade.php (Livewire\Dashboard\Canvas): the dashboard tabs, then every server of the team
    // with its resources and their running deployments. The canvas reloads every 5 s (data-poll).
    import CanvasHost from '@/components/canvas/CanvasHost.svelte';
    import CanvasListLink from '@/components/canvas/CanvasListLink.svelte';
    import DashboardTabs, { type DashboardTab } from '@/components/dashboard/DashboardTabs.svelte';

    let { canvas, listUrl, dashboardTabs }: { canvas: Record<string, string>; listUrl: string; dashboardTabs: DashboardTab[] } = $props();
</script>

<div class="flex h-full flex-col">
    <!-- Same inset as the content of the other pages. app.css moves it below the fixed top bar (.app-main-full). -->
    <div class="dashboard-canvas-tabs shrink-0 px-5 pt-4 pb-3 sm:px-8 lg:px-10">
        <DashboardTabs tabs={dashboardTabs} active="overview" />
    </div>
    <CanvasHost dataset={canvas} class="relative min-h-0 flex-1">
        <div data-ec-views class="flex items-center gap-2">
            <CanvasListLink {listUrl} view="list" />
        </div>
    </CanvasHost>
</div>
