<script lang="ts">
    // livewire/server/proxy/logs.blade.php (Livewire\Server\Proxy\Logs): the runtime log viewer of the coolify-proxy
    // container (livewire:project.shared.get-logs, not collapsible).
    import LogViewer from '@/components/server-proxy/LogViewer.svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Callout from '@/components/ui/Callout.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';

    let { serverLayout, status, running, canReadLogs, canExportRawLogs, container, timezone, maxLines, urls }: {
        serverLayout: ServerLayoutData;
        status: string;
        running: boolean;
        canReadLogs: boolean;
        canExportRawLogs: boolean;
        container: string;
        timezone: string | null;
        maxLines: number;
        urls: Record<'logs' | 'copy' | 'download', string>;
    } = $props();
</script>

<ServerLayout {serverLayout} activeMenu="proxy" activeSubMenu="logs">
    <div class="application-settings-form w-full">
        <SettingsSection title="Proxy logs" helper="Search, filter, follow, copy, or download recent output from the Coolify proxy container."
            flush class="logs-settings-section">
            {#snippet actions()}
                <StatusBadge {status} type={running ? 'success' : 'neutral'} class="logs-section-status-badge" />
            {/snippet}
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
        </SettingsSection>
    </div>
</ServerLayout>
