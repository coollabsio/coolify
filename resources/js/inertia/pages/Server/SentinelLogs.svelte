<script lang="ts">
    // livewire/server/sentinel/logs.blade.php (Livewire\Server\Sentinel\Logs): the runtime log viewer of the
    // coolify-sentinel container (livewire:project.shared.get-logs, not collapsible; components/server-proxy/LogViewer.svelte).
    import LogViewer from '@/components/server-proxy/LogViewer.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';

    let { serverLayout, enabled, status, canReadLogs, canExportRawLogs, container, timezone, maxLines, urls }: {
        serverLayout: ServerLayoutData;
        enabled: boolean;
        status: { label: string; type: StatusBadgeType } | null;
        canReadLogs: boolean;
        canExportRawLogs: boolean;
        container: string;
        timezone: string | null;
        maxLines: number;
        urls: Record<'logs' | 'copy' | 'download', string>;
    } = $props();
</script>

<ServerLayout {serverLayout} activeMenu="sentinel" activeSubMenu="logs">
    <div class="application-settings-form w-full">
        <SettingsSection title="Sentinel logs" helper="Search, filter, follow, copy, or download recent output from the Sentinel container."
            flush class="logs-settings-section">
            {#snippet actions()}
                {#if enabled && status}
                    <StatusBadge status={status.label} type={status.type} class="logs-section-status-badge" />
                {/if}
            {/snippet}
            {#if enabled}
                <div class="settings-log-panel">
                    {#if !canReadLogs}
                        <div>
                            <Callout type="info" title="Hidden (only admins can view)">
                                Container logs can contain secrets.
                            </Callout>
                        </div>
                    {:else}
                        <LogViewer {container} {timezone} {maxLines} {urls} {canExportRawLogs} />
                    {/if}
                </div>
            {:else}
                <Empty size="sm" title="Sentinel is unavailable" description="Sentinel does not run on build or Swarm servers." iconName="dashboard" />
            {/if}
        </SettingsSection>
    </div>
</ServerLayout>
