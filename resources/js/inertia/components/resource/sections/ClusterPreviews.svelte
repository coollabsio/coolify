<script lang="ts">
    // livewire/project/cluster-application/previews.blade.php (Sections\ClusterPreviewsSection): the preview settings, the
    // URL template, a manual deploy, and one card for each preview of a Git cluster application.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';
    import PreviewCard from './cluster-previews/PreviewCard.svelte';
    import PullRequests from './cluster-previews/PullRequests.svelte';
    import type { ClusterPreviewsProps } from './cluster-previews/types';

    let { sectionProps }: { resource: SectionResource; sectionProps: ClusterPreviewsProps } = $props();

    const { canUpdate, urls, pullRequestHost } = $derived(sectionProps);
    const enabled = $derived(sectionProps.settings.isPreviewDeploymentsEnabled);

    type Setting = 'isPreviewDeploymentsEnabled' | 'isPrDeploymentsPublicEnabled' | 'previewUsesProductionValues';
    // The selected values, until the reload brings the saved ones.
    let settings = $derived(sectionProps.settings);
    let toggling = $state(false);

    async function saveSetting(field: Setting, value: boolean): Promise<void> {
        const { body } = await sectionRequest<{ done?: boolean }>(urls.settings, { [field]: value }, { reload: configurationChangedReload });
        if (!body?.done) {
            settings = { ...sectionProps.settings };
        }
    }

    async function toggle(): Promise<void> {
        toggling = true;
        await saveSetting('isPreviewDeploymentsEnabled', !enabled);
        toggling = false;
    }

    // The poll changes the field only when another user saved a template.
    let savedTemplate = $state(untrack(() => sectionProps.settings.previewUrlTemplate));
    let template = $state(untrack(() => sectionProps.settings.previewUrlTemplate));
    let savingTemplate = $state(false);
    const templateDirty = $derived(template !== savedTemplate);
    const templateProp = $derived(sectionProps.settings.previewUrlTemplate);
    $effect(() => {
        const next = templateProp;
        untrack(() => {
            if (!templateDirty) {
                template = next;
            }
            savedTemplate = next;
        });
    });

    async function saveTemplate(reset = false): Promise<void> {
        savingTemplate = true;
        const sent = template;
        const { body } = await sectionRequest<{ done?: boolean }>(urls.template, reset ? { reset: true } : { previewUrlTemplate: sent });
        savingTemplate = false;
        // The reload brings the saved template; a field without changes takes it.
        if (body?.done && template === sent) {
            savedTemplate = sent;
        }
    }

    let pullRequestNumber = $state<string | number | null>('');
    let deploying = $state<'manual' | number | null>(null);
    /** Why the last deploy has no domain. */
    let domainError = $state<string | null>(null);

    async function deploy(kind: 'manual' | number): Promise<void> {
        deploying = kind;
        domainError = null;
        const [url, data] = kind === 'manual' ? [urls.deploy, { pullRequestNumber }] : [urls.deployPullRequest, { number: kind }];
        const { body } = await sectionRequest<{ done?: boolean; domainError?: string | null }>(url, data, { reload: configurationChangedReload });
        deploying = null;
        domainError = body?.domainError ?? null;
        if (kind === 'manual' && body?.done) {
            pullRequestNumber = '';
        }
    }
</script>

{#snippet accessHelper()}
    When public, anyone can trigger PR deployments. Otherwise only PRs from branches in the same repository are deployed and fork PRs are blocked.<br><br><span class="font-bold">Secrets:</span> the code of a fork PR can read all environment variables of its preview. A preview of a fork PR gets only the preview variables, no production values, and no outbound firewall rules of this application. Its build shares the BuildKit cache of the build server with production builds.
{/snippet}
{#snippet productionHelper()}
    <span class="font-bold">Use production values:</span> a preview of a PR from the same repository gets the production value of each variable that has no preview variable.<br><span class="font-bold">Preview variables only:</span> previews get only the preview variables. Use this when untrusted code can run in previews, or when production secrets must not reach previews.<br><br>Set the preview variables on the Environment Variables tab. They apply at the next deploy of a preview.
{/snippet}
{#snippet settingsActions()}
    {#if pullRequestHost}
        <PullRequests host={pullRequestHost} url={urls.pullRequests} deploying={typeof deploying === 'number' ? deploying : null} ondeploy={deploy} />
    {/if}
    <Button onclick={toggle} loading={toggling} isHighlighted={!enabled}>{enabled ? 'Disable' : 'Enable'} preview deployments</Button>
{/snippet}
{#snippet templateActions()}
    <Button onclick={() => saveTemplate(true)}>Reset template</Button>
{/snippet}

<div class="flex flex-col gap-6">
    <SettingsSection id="preview-settings-section" title="Preview settings" actions={canUpdate ? settingsActions : undefined}
        helper="Automatic pull request deployments, who can trigger them, and preview variables.">
        <div class="grid w-full gap-4 md:grid-cols-2">
            <Listbox id="isPrDeploymentsPublicEnabled" label="PR deployment access" helper={accessHelper} disabled={!canUpdate || !enabled}
                bind:value={() => String(settings.isPrDeploymentsPublicEnabled), (value: ListboxValue) => (settings = { ...settings, isPrDeploymentsPublicEnabled: value === 'true' })}
                onchange={(value) => saveSetting('isPrDeploymentsPublicEnabled', value === 'true')}
                options={[{ value: 'false', label: 'Repository members only' }, { value: 'true', label: 'Public (fork PRs allowed)' }]} />
            <Listbox id="previewUsesProductionValues" label="Production values" helper={productionHelper} disabled={!canUpdate}
                bind:value={() => String(settings.previewUsesProductionValues), (value: ListboxValue) => (settings = { ...settings, previewUsesProductionValues: value === 'true' })}
                onchange={(value) => saveSetting('previewUsesProductionValues', value === 'true')}
                options={[{ value: 'true', label: 'Use production values' }, { value: 'false', label: 'Preview variables only' }]} />
        </div>
    </SettingsSection>

    <form onsubmit={(event) => { event.preventDefault(); void saveTemplate(); }} class="application-settings-form flex flex-col">
        {#if canUpdate}
            <UnsavedBar dirty={templateDirty} saving={savingTemplate} onsave={() => saveTemplate()} />
        {/if}
        <SettingsSection id="preview-template-section" title="Preview URL template" actions={canUpdate ? templateActions : undefined}
            helper="Define how Coolify generates domains for pull request deployments.">
            <Input id="previewUrlTemplate" label="URL template" bind:value={template} dirty={templateDirty} disabled={!canUpdate}
                helper={'Use {{ random }} for a random subdomain, {{ pr_id }} for the pull request number, or {{ domain }} for the application domain. Without a domain, {{ domain }} is a generated domain. A new template applies to new previews.'} />
        </SettingsSection>
    </form>

    {#if canUpdate}
        <SettingsSection id="manual-preview-section" title="Manual preview"
            helper="Deploy a preview of a pull request by its number. Coolify builds the latest commit of the pull request.">
            <form onsubmit={(event) => { event.preventDefault(); void deploy('manual'); }} class="flex flex-col gap-4">
                <div class="grid gap-4 md:grid-cols-[minmax(0,1fr)_auto] md:items-end">
                    <Input id="pullRequestNumber" label="Pull request number" type="number" min="1" placeholder="12" required bind:value={pullRequestNumber} />
                    <Button type="submit" loading={deploying === 'manual'}>Deploy preview</Button>
                </div>
                <Callout type="warning" title="You decide to trust this code">
                    A manual deploy treats the pull request like one from a branch of this repository, also when it is from a fork. The preview gets the production values when Use production values is on, and the outbound firewall rules of this application. Check the code of the pull request first.
                </Callout>
                {#if domainError}
                    <Callout type="warning" title="The preview has no domain">{domainError}</Callout>
                {/if}
            </form>
        </SettingsSection>
    {/if}

    <SettingsSection id="preview-deployments-section" title="Preview deployments" flush
        helper="Manage domains, deployments, logs, and lifecycle actions for configured previews. A preview runs on the first server of this application, with new empty volumes.">
        {#each sectionProps.previews as preview (preview.uuid)}
            <PreviewCard {preview} {sectionProps} />
        {:else}
            <Empty title="No preview deployments" iconName="eye"
                description={enabled ? 'Open a pull request, or deploy one manually.' : 'Enable preview deployments, or deploy a pull request manually.'} />
        {/each}
    </SettingsSection>
</div>
