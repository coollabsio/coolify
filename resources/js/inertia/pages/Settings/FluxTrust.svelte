<script lang="ts">
    // livewire/settings/flux-trust.blade.php (Livewire\Settings\FluxTrust): the rotation of the instance-wide Flux CA
    // and the trust bundle of each cluster server.
    import { router } from '@inertiajs/svelte';
    import { postAction } from '@/components/security/api';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge, { type StatusBadgeType } from '@/components/ui/StatusBadge.svelte';
    import type { ConfirmationPayload } from '@/lib/confirmation';

    type Step = 'start' | 'continue' | 'force-continue' | 'cancel' | 'retry-distribution';
    type TrustNode = {
        uuid: string;
        name: string;
        team: string | null;
        is_usable: boolean;
        connected: boolean;
        supports_update: boolean | null;
        version: number | null;
        acknowledged: boolean;
        error: string | null;
        blocking: boolean;
    };
    /** App\Support\FluxTrustPage::data(). */
    type Trust = {
        bundleVersion: number;
        inProgress: boolean;
        rotationStatus: string | null;
        statusLabel: string;
        statusType: StatusBadgeType;
        nextStep: string | null;
        nextStepLabel: string | null;
        nextStepActions: string[];
        blocking: number;
        pending: number;
        acknowledged: number;
        lastError: string | null;
        forced: boolean;
        guide: { title: string; text: string; type: string } | null;
        nodes: TrustNode[];
    };

    let { trust, stepUrls }: { trust: Trust; stepUrls: Record<Step, string> } = $props();

    let retrying = $state(false);

    // Servers acknowledge the bundle in the background, so poll while a rotation runs (wire:poll.5s).
    const inProgress = $derived(trust.inProgress);
    $effect(() => {
        if (!inProgress) {
            return;
        }
        const timer = setInterval(() => {
            if (document.visibilityState === 'visible') {
                router.reload({ only: ['trust'] });
            }
        }, 5000);
        return () => clearInterval(timer);
    });

    const run = (step: Step) => async (payload?: ConfirmationPayload): Promise<true> => {
        await postAction(stepUrls[step], {}, payload);
        router.reload({ only: ['trust'] });
        return true;
    };

    async function retryDistribution(): Promise<void> {
        retrying = true;
        try {
            await run('retry-distribution')();
        } catch {
            // postAction() showed the error toast.
        } finally {
            retrying = false;
        }
    }

    const detailLabel = 'text-xs font-medium text-neutral-500 dark:text-fg-dim';
    const detailValue = 'mt-1 text-sm font-medium text-neutral-950 dark:text-fg';
</script>

<SettingsLayout>
    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <SettingsSection title="Flux certificate authority"
            helper="Sentinel on every cluster server verifies Flux with this instance-wide CA. Rotation first sends a bundle with the old and new CA over the secure Flux connection, then switches the Flux certificate, then removes the old CA.">
            <dl class="grid gap-x-6 gap-y-5 sm:grid-cols-2 lg:grid-cols-4">
                <div>
                    <dt class={detailLabel}>Rotation</dt>
                    <dd class="mt-1"><StatusBadge status={trust.statusLabel} type={trust.statusType} /></dd>
                </div>
                <div>
                    <dt class={detailLabel}>Trust bundle version</dt>
                    <dd class={detailValue}>{trust.bundleVersion}</dd>
                </div>
                {#if trust.inProgress}
                    <div>
                        <dt class={detailLabel}>Servers acknowledged</dt>
                        <dd class={detailValue}>
                            {trust.acknowledged} / {trust.nodes.length}
                        </dd>
                    </div>
                    <div>
                        <dt class={detailLabel}>Blocking servers</dt>
                        <dd class="mt-1 text-sm font-medium {trust.blocking > 0 ? 'text-warning' : 'text-neutral-950 dark:text-fg'}">{trust.blocking}</dd>
                    </div>
                {/if}
            </dl>

            {#if trust.lastError}
                <p class="mt-4 text-[12px] text-red-600 dark:text-red-400">{trust.lastError}</p>
            {/if}
            {#if trust.forced}
                <p class="mt-4 text-[12px] text-warning">
                    A step was forced. Run Repair trust over SSH on cluster servers that cannot connect.
                </p>
            {/if}

            {#if trust.guide}
                <Callout type={trust.guide.type} title={trust.guide.title} class="mt-4">{trust.guide.text}</Callout>
            {/if}

            <div class="mt-4 flex flex-wrap items-center gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
                <!-- Like the wire:key of the Blade view: a new state gets new dialogs. -->
                {#key `${trust.rotationStatus}-${trust.nextStep}-${trust.blocking > 0}-${trust.pending > 0}`}
                    {#if !trust.inProgress}
                        <ModalConfirmation title="Start Flux CA rotation?" buttonTitle="Start rotation" onsubmit={run('start')}
                            actions={[
                                'Coolify creates a new certificate authority.',
                                'Connected cluster servers receive a trust bundle with the old and new CA over Flux.',
                                'Nothing switches until you continue the rotation.',
                            ]} confirmWithText={false} confirmWithPassword={false} step2ButtonText="Start rotation" />
                    {:else}
                        {#if trust.nextStepLabel && (trust.blocking === 0 || trust.nextStep === 'retire')}
                            <ModalConfirmation title="{trust.nextStepLabel}?" buttonTitle={trust.nextStepLabel} isHighlightedButton
                                onsubmit={run('continue')} actions={trust.nextStepActions} confirmWithText={false}
                                confirmWithPassword={false} step2ButtonText={trust.nextStepLabel} />
                        {:else if trust.nextStepLabel}
                            <ModalConfirmation title="Force: {trust.nextStepLabel}?" buttonTitle="Force: {trust.nextStepLabel}" isErrorButton
                                onsubmit={run('force-continue')} actions={trust.nextStepActions}
                                warningMessage="{trust.blocking} usable cluster server(s) have not acknowledged the trust bundle. They may lose their Flux connection and need Repair trust over SSH."
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Force: {trust.nextStepLabel}" />
                        {/if}
                        {#if trust.pending > 0}
                            <Button loading={retrying} onclick={retryDistribution}>Retry delivery</Button>
                        {/if}
                        {#if trust.rotationStatus === 'distributing'}
                            <ModalConfirmation title="Cancel Flux CA rotation?" buttonTitle="Cancel rotation" isErrorButton
                                onsubmit={run('cancel')} actions={[
                                    'The new CA is discarded and its private key is erased.',
                                    'Cluster servers receive a trust bundle with the old CA only.',
                                ]} confirmWithText={false} confirmWithPassword={false} step2ButtonText="Cancel rotation" />
                        {/if}
                    {/if}
                {/key}
            </div>
        </SettingsSection>

        <SettingsSection title="Cluster servers"
            helper="The trust bundle each cluster server acknowledged. Offline servers receive the bundle when they reconnect. Servers whose Sentinel cannot receive bundles over Flux need Repair trust from the server's Sentinel page.">
            {#if trust.nodes.length === 0}
                <Empty size="sm" title="No cluster servers" description="Cluster servers appear here after they are added." iconName="servers" />
            {:else}
                <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                    {#each trust.nodes as node (node.uuid)}
                        <div class="flex flex-wrap items-center justify-between gap-3 py-3">
                            <div class="min-w-0 flex-1">
                                <div class="flex min-w-0 flex-wrap items-center gap-2">
                                    <span class="truncate text-[13px] font-semibold text-black dark:text-fg">{node.name}</span>
                                    <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{node.team ?? ''}</span>
                                </div>
                                <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                    Bundle {node.version ?? 'unknown'}
                                    · {node.connected ? 'Connected' : 'Offline'}
                                    {#if !node.is_usable}
                                        · Not usable, not required
                                    {/if}
                                    {#if node.supports_update === false}
                                        · Needs Sentinel upgrade or SSH repair
                                    {/if}
                                </p>
                                {#if node.error}
                                    <p class="text-[12px] text-red-600 dark:text-red-400">{node.error}</p>
                                {/if}
                            </div>
                            {#if node.acknowledged}
                                <StatusBadge status="Acknowledged" type="success" />
                            {:else if node.blocking}
                                <StatusBadge status="Blocking" type="warning" />
                            {:else}
                                <StatusBadge status="Pending" type="neutral" />
                            {/if}
                        </div>
                    {/each}
                </div>
            {/if}
        </SettingsSection>
    </div>
</SettingsLayout>
