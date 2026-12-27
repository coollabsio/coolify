<script lang="ts" module>
    /** ServerProxyController::history(). */
    export type ProxyHistory = {
        maxVersions: number;
        versions: {
            uuid: string;
            savedAt: string;
            savedAtIso: string;
            by: string;
            source: string;
            hash: string;
            isCurrent: boolean;
            isApplied: boolean;
        }[];
        /** `__uuid__` stands for the version uuid. */
        urls: { diff: string; restore: string };
    };
</script>

<script lang="ts">
    // livewire/server/proxy-configuration-history.blade.php: the saved versions of the proxy file, "Compare with
    // current" (a Monaco diff editor in a dialog), and "Restore" (Livewire restoreConfigurationVersion()).
    import { requestJson } from '@/components/server/api';
    import Modal from '@/components/ui/Modal.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import MonacoEditor from '@/components/ui/MonacoEditor.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { postAction, succeeded } from './action';
    import type { ProxyWarnings } from '@/pages/Server/Proxy/Show.svelte';

    let { history, onrestored }: {
        history: ProxyHistory;
        /** The restored file and the version callouts for it. */
        onrestored: (configuration: string, warnings: ProxyWarnings) => void;
    } = $props();

    type Diff = { original: string; modified: string; label: string };
    let diff = $state<Diff | null>(null);
    let diffOpen = $state(false);

    const url = (template: string, uuid: string): string => template.replace('__uuid__', encodeURIComponent(uuid));

    async function openDiff(uuid: string): Promise<void> {
        const answer = await requestJson<Diff>(url(history.urls.diff, uuid), { method: 'POST' });
        if (answer) {
            diff = answer;
            diffOpen = true;
        }
    }

    async function restore(uuid: string): Promise<true> {
        const answer = await postAction<{ configuration?: string; warnings?: ProxyWarnings }>(url(history.urls.restore, uuid));
        if (succeeded(answer) && answer?.configuration !== undefined && answer.warnings) {
            onrestored(answer.configuration, answer.warnings);
        }
        return true;
    }
</script>

<SettingsSection id="server-proxy-history-section" title="Configuration history"
    helper="Coolify keeps the last {history.maxVersions} versions of the proxy configuration. Compare a version with the current configuration, or restore it. Restart the proxy to apply a restored version."
    flush>
    <!-- The x-data wrapper of the Blade view: the flush body rounds only its first two levels. -->
    <div>
        <div class="overflow-x-auto">
            <div class="data-table">
                <div class="data-table-header proxy-configuration-versions-table-grid">
                    <span>Saved</span>
                    <span>By</span>
                    <span>Source</span>
                    <span>Hash</span>
                    <span>Status</span>
                    <span class="text-right">Actions</span>
                </div>
                {#each history.versions as version (version.uuid)}
                    <div class="data-table-row proxy-configuration-versions-table-grid border-b border-neutral-200 last:border-b-0 dark:border-white/[0.08]">
                        <div class="truncate text-[12px] text-neutral-950 dark:text-fg" title={version.savedAtIso}>
                            {version.savedAt}
                        </div>
                        <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                            {version.by}
                        </div>
                        <div class="truncate text-[11px] text-neutral-600 dark:text-fg-dim">
                            {version.source}
                        </div>
                        <div class="font-mono text-[11px] text-neutral-600 dark:text-fg-dim">
                            {version.hash}
                        </div>
                        <div class="flex min-w-0 flex-wrap items-center gap-2">
                            {#if version.isCurrent}
                                <StatusBadge status="Current" type="success" size="sm" />
                            {/if}
                            {#if version.isApplied}
                                <StatusBadge status="Applied" type="neutral" size="sm" />
                            {/if}
                        </div>
                        <div class="flex items-center justify-end gap-1">
                            {#if !version.isCurrent}
                                <RowActions label="Version actions">
                                    <RowAction onclick={() => openDiff(version.uuid)}>
                                        Compare with current
                                    </RowAction>
                                    <ModalConfirmation title="Restore Proxy Configuration?" buttonFullWidth
                                        actions={[
                                            `Save the version from ${version.savedAt} as the current proxy configuration.`,
                                            'The current configuration stays in the history.',
                                            'Restart the proxy to apply it.',
                                        ]}
                                        warningMessage="The proxy uses the restored configuration after the next restart. You can restore the current configuration again from this history."
                                        step2ButtonText="Restore Configuration" confirmWithText={false} confirmWithPassword={false}
                                        onsubmit={() => restore(version.uuid)}>
                                        {#snippet trigger()}
                                            <RowAction>Restore</RowAction>
                                        {/snippet}
                                    </ModalConfirmation>
                                </RowActions>
                            {/if}
                        </div>
                    </div>
                {/each}
            </div>
        </div>
    </div>
</SettingsSection>

{#if diff}
    <Modal title="Compare configuration" subtitle={`Left: version ${diff.label}. Right: current configuration.`} isScreenWidth bind:open={diffOpen}>
        <!-- The editor is disposed when the dialog closes (closeEditor()). -->
        {#if diffOpen}
            {#key diff}
                <div class="h-[70vh] w-full" style="--editor-height: 70vh">
                    <MonacoEditor id="proxy-configuration-diff-editor" language="yaml" readonly original={diff.original} value={diff.modified} />
                </div>
            {/key}
        {/if}
    </Modal>
{/if}
