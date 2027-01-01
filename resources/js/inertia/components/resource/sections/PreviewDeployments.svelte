<script lang="ts">
    // livewire/project/application/previews.blade.php (Sections\PreviewDeploymentsSection): the preview settings with
    // the pull request list, the preview URL template (preview/form.blade.php), the manual preview of Docker Image
    // applications, and the previews (components/previews/PreviewRow.svelte).
    import { openPage } from '@/lib/shell.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SkeletonList from '@/components/ui/skeleton/List.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import PreviewRow from '@/components/previews/PreviewRow.svelte';
    import type { PreviewDeploymentsProps } from '@/components/previews/types';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';
    import { onPropReload } from '@/lib/propReload';

    type PullRequest = { number: number; title: string; htmlUrl: string | null; rawHtmlUrl: string | null };

    let { sectionProps }: { resource: SectionResource; sectionProps: PreviewDeploymentsProps } = $props();


    let busy = $state<string | null>(null);

    // Preview settings
    let publicAccess = $state<string | number | null>(sectionProps.isPrDeploymentsPublicEnabled ? 'true' : 'false');
    let productionValues = $state<string | number | null>(sectionProps.useProductionValuesInPreviews ? 'true' : 'false');
    let approvalRequired = $state<string | number | null>(sectionProps.isPrDeploymentsPublicApprovalRequired ? 'true' : 'false');
    onPropReload('sectionProps', () => {
        publicAccess = sectionProps.isPrDeploymentsPublicEnabled ? 'true' : 'false';
        productionValues = sectionProps.useProductionValuesInPreviews ? 'true' : 'false';
        approvalRequired = sectionProps.isPrDeploymentsPublicApprovalRequired ? 'true' : 'false';
    });

    /** Previews::savePreviewSettings(): the toggle, PR deployment access, and New preview variables. */
    function saveSettings(enabled: boolean, isPublic: boolean, useProductionValues = productionValues === 'true'): Promise<unknown> {
        return sectionRequest(sectionProps.urls.settings, {
            isPreviewDeploymentsEnabled: enabled,
            isPrDeploymentsPublicEnabled: isPublic,
            useProductionValuesInPreviews: useProductionValues,
        }, { reload: ['sectionProps', 'layout'] });
    }

    /** Previews::saveForkApprovalSetting(). */
    function saveForkApproval(value: string | number | null): Promise<unknown> {
        return sectionRequest(sectionProps.urls.forkApproval, { isPrDeploymentsPublicApprovalRequired: value === 'true' }, { reload: ['sectionProps', 'layout'] });
    }

    async function toggle(): Promise<void> {
        busy = 'toggle';
        await saveSettings(!sectionProps.isPreviewDeploymentsEnabled, sectionProps.isPrDeploymentsPublicEnabled);
        busy = null;
    }

    // Pull requests (load_prs)
    let pullRequests = $state<PullRequest[]>([]);
    let rateLimitRemaining = $state<number | null>(null);
    let loadingPrs = $state(false);

    async function loadPullRequests(): Promise<void> {
        loadingPrs = true;
        const result = await sectionRequest<{ pullRequests: PullRequest[]; rateLimitRemaining: number }>(sectionProps.urls.pullRequests, {}, { reload: [] });
        loadingPrs = false;
        // A failed load keeps the loaded list (Previews::load_prs() sets only the rate limit).
        pullRequests = result.body?.pullRequests ?? pullRequests;
        rateLimitRemaining = result.body?.rateLimitRemaining ?? rateLimitRemaining;
    }

    async function addPullRequest(pullRequest: PullRequest, deploy: boolean): Promise<void> {
        busy = `${deploy ? 'deploy' : 'add'}-${pullRequest.number}`;
        // Previews::add() dispatches update_links: the heading (layout) reloads too.
        const result = await sectionRequest<{ redirect?: string }>(sectionProps.urls.add, {
            pullRequestId: pullRequest.number, htmlUrl: pullRequest.rawHtmlUrl, deploy,
        }, { reload: configurationChangedReload });
        busy = null;
        if (result.body?.redirect) {
            openPage(result.body.redirect);
        }
    }

    // Preview URL template (Preview\Form)
    let savedTemplate = $state(sectionProps.previewUrlTemplate);
    let template = $state(sectionProps.previewUrlTemplate);
    let templateError = $state<string | null>(null);
    let savingTemplate = $state(false);
    const templateDirty = $derived(template !== savedTemplate);

    async function saveTemplate(reset = false): Promise<void> {
        savingTemplate = !reset;
        busy = reset ? 'reset' : null;
        const result = await sectionRequest(sectionProps.urls.template, reset ? { reset: true } : { previewUrlTemplate: template });
        savingTemplate = false;
        busy = null;
        templateError = result.errors.previewUrlTemplate ?? null;
    }

    // The field follows the saved template after each reload (Form::generateRealUrl() after a save).
    let lastTemplateProp = sectionProps.previewUrlTemplate;
    $effect(() => {
        const next = sectionProps.previewUrlTemplate;
        if (next !== lastTemplateProp) {
            lastTemplateProp = next;
            savedTemplate = next;
            template = next;
        }
    });

    // Manual preview (Docker Image applications)
    let manualPullRequestId = $state<string | number>('');
    let manualDockerTag = $state('');
    let manualErrors = $state<Record<string, string>>({});

    async function addManualPreview(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        busy = 'manual';
        const result = await sectionRequest<{ redirect?: string }>(sectionProps.urls.manual, { manualPullRequestId, manualDockerTag }, { reload: configurationChangedReload });
        busy = null;
        manualErrors = result.errors;
        if (result.body?.redirect) {
            openPage(result.body.redirect);
            return;
        }
        if (result.ok) {
            manualPullRequestId = '';
            manualDockerTag = '';
        }
    }
</script>

{#snippet prAccessHelper()}
    When public, anyone can trigger PR deployments. Otherwise only PRs from branches in the same repository are deployed and fork PRs are blocked. This setting applies only while preview deployments are enabled. When they are disabled, previews that you deploy by hand are deployed as repository members only.<br><br><span class="font-bold">Docker Compose:</span> with repository members only, a preview of a branch in the same repository deploys the compose file of its PR. Public previews, and previews added by PR number or through the API, deploy the compose file of the base branch.<br><br><span class="font-bold">Secrets:</span> the code of a fork PR can read all environment variables of its preview. When public, previews do not get preview variables that have the production value (marked 'Production value', after shared variables are resolved), also after the production value changes, and shared variables are resolved only in preview variables, not in the compose file. This is not full isolation: the preview runs on the same server as production. Give previews their own values, and do not use production secrets in them.
{/snippet}

{#snippet productionValuesHelper()}
    Coolify adds a preview copy of each new production variable.<br><br><span class="font-bold">Copy production value:</span> the copy gets the production value.<br><span class="font-bold">Leave empty:</span> the copy gets only the name, and previews do not get preview variables that have the production value (marked 'Production value'). Use this when untrusted code can run in previews (for example, branches that cannot be merged, or bot PRs), or when production secrets must not reach previews.<br><br>Existing preview values do not change.
{/snippet}

{#snippet forkApprovalHelper()}
    When on, each new commit of a fork pull request waits until an admin approves it.<br><br><span class="font-bold">Warning:</span> when off, Coolify deploys every fork commit automatically, and the code of a fork can take control of the server.
{/snippet}

{#snippet settingsActions()}
                {#if sectionProps.canUpdate}
                    {#if sectionProps.isGithubAppSource}
                        <ModalInput title="Pull requests" subtitle="Load open pull requests from GitHub, then configure or deploy a preview." isLarge>
                            {#snippet content()}
                                <Button onclick={loadPullRequests} loading={loadingPrs}>
                                    Load pull requests
                                </Button>
                {/snippet}
                            {#snippet headerActions()}
                                {#if rateLimitRemaining !== null}
                                    <span class="text-xs text-neutral-500 dark:text-fg-dim">
                                        {rateLimitRemaining} requests remaining
                                    </span>
                                {/if}
                                <Button onclick={loadPullRequests} loading={loadingPrs}>
                                    Refresh
                                </Button>
                {/snippet}

                            {#if loadingPrs}
                                <div class="-m-4">
                                    <SkeletonList rows={3} buttons={2} label="Loading pull requests" />
                                </div>
                            {:else}
                                <div class="-m-4">
                                    {#each pullRequests as pullRequest (pullRequest.number)}
                                        <div
                                            class="flex flex-col gap-3 border-b border-neutral-200 px-4 py-3.5 last:border-b-0 sm:flex-row sm:items-center dark:border-white/[0.07]">
                                            <div
                                                class="flex h-9 min-w-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 px-1 font-mono text-xs font-semibold text-neutral-600 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                                                #{pullRequest.number}
                                            </div>
                                            <div class="min-w-0 flex-1">
                                                <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                                                    {pullRequest.title}
                                                </h4>
                                                {#if pullRequest.htmlUrl}
                                                    <a target="_blank"
                                                        class="mt-1 inline-flex items-center gap-1 text-xs text-neutral-500 hover:text-coollabs dark:text-fg-dim dark:hover:text-brand-light"
                                                        href={pullRequest.htmlUrl}>
                                                        Open on GitHub
                                                        <ExternalLink />
                                                    </a>
                                                {/if}
                                            </div>
                                            <div class="flex shrink-0 items-center gap-2">
                                                <Button onclick={() => addPullRequest(pullRequest, false)} loading={busy === `add-${pullRequest.number}`}>
                                                    Configure
                                                </Button>
                                                {#if sectionProps.canDeploy}
                                                    <Button onclick={() => addPullRequest(pullRequest, true)} loading={busy === `deploy-${pullRequest.number}`}>
                                                        Deploy preview
                                                    </Button>
                                                {/if}
                                            </div>
                                        </div>
                                    {:else}
                                        <Empty size="sm" title="No open pull requests"
                                            description="No open pull requests were found for this repository."
                                            iconName="sources" />
                                    {/each}
                                </div>
                            {/if}
                        </ModalInput>
                    {/if}
                    {#if sectionProps.isPreviewDeploymentsEnabled}
                        <Button onclick={toggle} loading={busy === 'toggle'}>
                            Disable preview deployments
                        </Button>
                    {:else}
                        <Button onclick={toggle} loading={busy === 'toggle'} isHighlighted>
                            Enable preview deployments
                        </Button>
                    {/if}
                {/if}
{/snippet}

<div class="flex flex-col gap-6">
    {#if sectionProps.gitBased || sectionProps.buildPack === 'dockerimage'}
        <SettingsSection id="preview-settings-section" title="Preview settings"
            helper={sectionProps.gitBased ? 'Automatic pull request deployments, who can trigger them, and preview variables.' : 'Values of new preview variables.'}
            actions={sectionProps.gitBased ? settingsActions : undefined}>
            <div class="grid w-full gap-4 md:grid-cols-2">
                {#if sectionProps.gitBased}
                    <Listbox id="isPrDeploymentsPublicEnabled" label="PR deployment access" helper={prAccessHelper}
                        bind:value={publicAccess}
                        onchange={(value) => saveSettings(sectionProps.isPreviewDeploymentsEnabled, value === 'true')}
                        options={[
                            { value: 'false', label: 'Repository members only' },
                            { value: 'true', label: 'Public (fork PRs allowed)' },
                        ]} disabled={!sectionProps.canUpdate || !sectionProps.isPreviewDeploymentsEnabled} />
                {/if}
                <Listbox id="useProductionValuesInPreviews" label="New preview variables" helper={productionValuesHelper}
                    bind:value={productionValues}
                    onchange={(value) => saveSettings(sectionProps.isPreviewDeploymentsEnabled, publicAccess === 'true', value === 'true')}
                    options={[
                        { value: 'true', label: 'Copy production value' },
                        { value: 'false', label: 'Leave empty' },
                    ]} disabled={!sectionProps.canUpdate} />
            </div>
            {#if publicAccess === 'true'}
                <div class="w-full">
                    <Listbox id="isPrDeploymentsPublicApprovalRequired" label="Require approval for fork pull requests" helper={forkApprovalHelper}
                        bind:value={approvalRequired} onchange={saveForkApproval}
                        options={[
                            { value: 'true', label: 'Required for each commit' },
                            { value: 'false', label: 'Not required (deploy automatically)' },
                        ]} disabled={!sectionProps.canUpdate || !sectionProps.isPreviewDeploymentsEnabled} />
                </div>
            {/if}
        </SettingsSection>
    {/if}

    <form onsubmit={(event) => { event.preventDefault(); saveTemplate(); }} class="application-settings-form flex flex-col">
        <UnsavedBar dirty={templateDirty} saving={savingTemplate} onsave={() => saveTemplate()} onreset={() => (template = savedTemplate)} />
        <SettingsSection id="preview-template-section" title="Preview URL template"
            helper="Define how Coolify generates domains for pull request deployments.">
            {#snippet actions()}
                {#if sectionProps.canUpdate}
                    <Button onclick={() => saveTemplate(true)} loading={busy === 'reset'}>
                        Reset template
                    </Button>
                {/if}
            {/snippet}

            <Input id="previewUrlTemplate" label="URL template" bind:value={template} error={templateError} dirty={templateDirty}
                helper={'Use {{ random }} for a random subdomain, {{ pr_id }} for the pull request number, or {{ domain }} for the application domain.'}
                disabled={!sectionProps.canUpdate} />

            {#if template}
                <div
                    class="mt-4 flex items-center justify-between gap-3 rounded-lg bg-neutral-100 px-3 py-2.5 ring-1 ring-neutral-200 dark:bg-white/[0.04] dark:ring-white/[0.07]">
                    <span class="text-[13px] text-neutral-500 dark:text-fg-dim">Generated pattern</span>
                    <code class="break-all text-right font-mono text-xs text-neutral-700 dark:text-fg">
                        {template}
                    </code>
                </div>
            {/if}
        </SettingsSection>
    </form>

    {#if sectionProps.previewServerName !== null}
        <Callout type="info" title="Preview deployment server">
            Preview deployments run on {sectionProps.previewServerName}.
        </Callout>
    {/if}

    {#if sectionProps.buildPack === 'dockerimage'}
        <SettingsSection id="manual-preview-section" title="Manual preview" helper="Deploy a preview directly from a Docker image tag.">
            <form onsubmit={addManualPreview}
                class="grid gap-4 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] md:items-end">
                <Input id="manualPullRequestId" label="Preview ID" type="number" min="1" bind:value={manualPullRequestId}
                    error={manualErrors.manualPullRequestId}
                    helper="A positive whole number, for example 1234. Used for domains, logs, container names, and cleanup." />
                <Input id="manualDockerTag" label="Docker tag" bind:value={manualDockerTag} error={manualErrors.manualDockerTag}
                    helper="For example, pr_1234." />
                {#if sectionProps.canDeploy}
                    <Button type="submit" loading={busy === 'manual'}>Deploy preview</Button>
                {/if}
            </form>
        </SettingsSection>
    {/if}

    <SettingsSection id="preview-deployments-section" title="Preview deployments"
        helper="Manage domains, deployments, logs, and lifecycle actions for configured previews." flush>
        {#each sectionProps.previews as preview (preview.id)}
            <PreviewRow {preview} {sectionProps} />
        {:else}
            <Empty title="No preview deployments"
                description="Configure a pull request or manual preview to create an isolated deployment."
                iconName="eye" />
        {/each}
    </SettingsSection>
</div>
