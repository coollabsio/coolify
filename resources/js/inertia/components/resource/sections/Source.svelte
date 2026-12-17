<script lang="ts">
    // livewire/project/application/source.blade.php (Sections\SourceSection): the repository, branch, and commit of
    // a git-based application, its SSH host keys, HTTPS credentials, deploy key, and Git source.
    import { untrack } from 'svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import GitIcon from '../GitIcon.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type SourceForm = {
        gitRepository: string;
        gitBranch: string;
        gitCommitSha: string | null;
        gitSshKnownHosts: string | null;
        gitHttpsUsername: string | null;
        gitHttpsPassword: string | null;
    };
    type Fingerprint = { id: string; published: boolean; host: string; type: string; fingerprint: string };
    type GitSource = { id: number; type: string; name: string; subtitle: string };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            form: SourceForm;
            hasGitHttpsPassword: boolean;
            links: { repository: string | null; gitApp: string | null; commits: string | null };
            showHostKeys: boolean;
            fingerprints: Fingerprint[];
            showHttpsCredentials: boolean;
            privateKey: { id: number; name: string | null } | null;
            privateKeys: { id: number; name: string }[];
            currentSource: GitSource | null;
            sources: GitSource[];
            sourcesUrl: string;
            url: string;
        };
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<SourceForm>({ ...sectionProps.form });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<SourceForm>({ ...sectionProps.form });
    let errors = $state<Record<string, string>>({});
    let busy = $state<string | null>(null);
    let editManually = $state(false);
    /** The keys that the Git host sends now (Livewire $fetchedHostKeys), until the user accepts or declines them. */
    let fetched = $state<{ lines: string[]; fingerprints: { host: string; type: string; fingerprint: string }[] }>({ lines: [], fingerprints: [] });

    $effect.pre(() => {
        const next = sectionProps.form;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const canUpdate = $derived(sectionProps.canUpdate);
    const isDirty = (field: keyof SourceForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof SourceForm)[]).some(isDirty));

    async function run(action: string, data: Record<string, unknown> = {}, layout = false): Promise<boolean> {
        busy = action;
        const result = await sectionRequest<{ fetched?: string[]; fingerprints?: { host: string; type: string; fingerprint: string }[] }>(
            sectionProps.url, { action, ...data }, { reload: layout ? ['sectionProps', 'layout'] : ['sectionProps'] });
        busy = null;
        errors = result.errors;
        if (result.errors.gitSshKnownHosts) {
            editManually = true;
        }
        if (action === 'fetchHostKeys' && result.body?.fetched) {
            fetched = { lines: result.body.fetched, fingerprints: result.body.fingerprints ?? [] };
        }

        return result.ok;
    }

    /** The form and the host keys when the page was loaded (Livewire $loadedGitSshKnownHosts). */
    const formData = (): Record<string, unknown> => ({ ...form, loadedGitSshKnownHosts: snapshot.gitSshKnownHosts });

    const submit = (): Promise<boolean> => run('submit', formData(), true);

    async function accept(): Promise<void> {
        if (await run('acceptFetchedHostKeys', { fetched: fetched.lines })) {
            fetched = { lines: [], fingerprints: [] };
        }
    }

    const fingerprintGrid = 'grid-cols-[minmax(0,1fr)_7rem_minmax(0,2fr)_1.75rem]';
</script>

<div class="application-settings-form flex flex-col gap-6">
    <form onsubmit={(event) => { event.preventDefault(); submit(); }} class="flex flex-col gap-6">
        <UnsavedBar dirty={formDirty} saving={busy === 'submit'} onsave={submit} />

        <SettingsSection title="Repository" description="Configure the Git repository, branch, and commit Coolify deploys.">
            {#snippet actions()}
                <div class="flex flex-wrap items-center gap-2">
                    {#if sectionProps.links.repository}
                        <a target="_blank" class="button" href={sectionProps.links.repository}>
                            Repository
                            <ExternalLink />
                        </a>
                    {/if}
                    {#if sectionProps.links.gitApp}
                        <a target="_blank" class="button" href={sectionProps.links.gitApp}>
                            Git app
                            <ExternalLink />
                        </a>
                    {/if}
                    {#if sectionProps.links.commits}
                        <a target="_blank" class="button" href={sectionProps.links.commits}>
                            Commits
                            <ExternalLink />
                        </a>
                    {/if}
                </div>
            {/snippet}

            <div class="grid gap-4 lg:grid-cols-2">
                <Input placeholder="coollabsio/coolify-example" id="gitRepository" label="Repository" disabled={!canUpdate}
                    bind:value={form.gitRepository} dirty={isDirty('gitRepository')} error={errors.gitRepository} />
                <Input placeholder="main" id="gitBranch" label="Branch" disabled={!canUpdate}
                    bind:value={form.gitBranch} dirty={isDirty('gitBranch')} error={errors.gitBranch} />
                <Input placeholder="HEAD" id="gitCommitSha" label="Commit SHA" disabled={!canUpdate}
                    bind:value={form.gitCommitSha} dirty={isDirty('gitCommitSha')} error={errors.gitCommitSha} />
            </div>
        </SettingsSection>

        {#if sectionProps.showHostKeys}
            <SettingsSection id="ssh-host-keys" title="SSH host keys" flush
                description="The host keys that git over SSH accepts for self-hosted Git hosts. On the first deployment, Coolify saves the key that the host sends, and later deployments fail if the key changes. To accept a new key (also of a submodule host), click Fetch current host key, compare the fingerprint with the fingerprint from the administrator of the Git host, and click Accept. GitHub, GitLab.com, and Bitbucket Cloud always accept their published keys. If GitHub or Bitbucket Cloud changes its keys, click Fetch current host key to read the new keys from their official HTTPS endpoint. If GitLab.com changes its keys, click Fetch current host key and compare the fingerprint with the keys on docs.gitlab.com.">
                {#snippet actions()}
                    {#if canUpdate}
                        <button type="button" class="button" onclick={() => (editManually = !editManually)} aria-expanded={editManually} aria-controls="manual-host-keys">
                            <Reicon name="edit" class="size-3.5" />
                            Edit manually
                        </button>
                        <Button loading={busy === 'fetchHostKeys'} onclick={() => run('fetchHostKeys')}>
                            Fetch current host key
                        </Button>
                    {/if}
                {/snippet}
                {#if fetched.lines.length > 0}
                    <Callout type="warning" title="Compare these fingerprints before you accept them" class="mb-4">
                        <p>These are the keys that the Git host sends now. Accept them only if the fingerprint is the same
                            as the fingerprint from the administrator of the Git host.</p>
                        <ul class="my-2 flex flex-col gap-1">
                            {#each fetched.fingerprints as fingerprint, index (index)}
                                <li class="break-all"><span class="font-medium">{fingerprint.host}</span>
                                    {fingerprint.type} <span class="font-mono">{fingerprint.fingerprint}</span></li>
                            {/each}
                        </ul>
                        <div class="flex flex-wrap gap-2">
                            <Button loading={busy === 'acceptFetchedHostKeys'} onclick={accept}>Accept</Button>
                            <Button onclick={() => (fetched = { lines: [], fingerprints: [] })}>Decline</Button>
                        </div>
                    </Callout>
                {/if}
                {#if sectionProps.fingerprints.length === 0}
                    <Empty size="sm" iconName="keys" title="No saved host keys"
                        description="The next deployment saves the key that the Git host sends. To save it now, click Fetch current host key." />
                {:else}
                    <div class="data-table">
                        <div class="min-w-[36rem]">
                            <div class="grid {fingerprintGrid} items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                                <span class="pl-11">Host</span><span>Type</span><span>Fingerprint</span><span></span>
                            </div>
                            <ul class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                                {#each sectionProps.fingerprints as fingerprint (fingerprint.id)}
                                    <li class="grid min-h-14 {fingerprintGrid} items-center gap-3 px-4 py-2.5 transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                                        <div class="flex min-w-0 items-center gap-3">
                                            <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim"><Reicon name="keys" class="size-4" /></div>
                                            <div class="min-w-0">
                                                <span class="break-all text-[13px] font-semibold text-black dark:text-fg">{fingerprint.host}</span>
                                                {#if fingerprint.published}
                                                    <p class="text-[12px] text-neutral-500 dark:text-fg-dim">Published by the provider, used for every deployment</p>
                                                {/if}
                                            </div>
                                        </div>
                                        <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{fingerprint.type}</span>
                                        <span class="break-all font-mono text-[12px] text-neutral-500 dark:text-fg-dim">{fingerprint.fingerprint}</span>
                                        {#if fingerprint.published}
                                            <span></span>
                                        {:else if canUpdate}
                                            <ModalConfirmation class="!w-auto shrink-0" title="Remove host key?" buttonTitle="Remove" isErrorButton
                                                actions={[
                                                    `The host key ${fingerprint.fingerprint} of ${fingerprint.host} will be removed.`,
                                                    'The next deployment saves the key that the Git host sends then, without a check.',
                                                ]} confirmWithPassword={false} confirmWithText={false} step2ButtonText="Remove host key"
                                                onsubmit={async () => { await run('removeHostKey', { id: fingerprint.id }); return true; }}>
                                                {#snippet trigger()}
                                                    <button type="button"
                                                        class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                                        title="Remove host key" aria-label="Remove host key of {fingerprint.host}">
                                                        <Reicon name="trash" class="size-3.5" />
                                                    </button>
                                                {/snippet}
                                            </ModalConfirmation>
                                        {/if}
                                    </li>
                                {/each}
                            </ul>
                        </div>
                    </div>
                {/if}
                {#if canUpdate}
                    <div id="manual-host-keys" class="p-4" hidden={!editManually}>
                        <div>
                            <Textarea id="gitSshKnownHosts" rows={4} label="Known hosts"
                                helper="One line for each key: host key-type key. Use [host]:port for a custom SSH port. GitHub and Bitbucket Cloud use their published keys and cannot be added here. Click Save to apply."
                                placeholder="[git.example.com]:2222 ssh-ed25519 AAAA..." bind:value={form.gitSshKnownHosts}
                                dirty={isDirty('gitSshKnownHosts')} error={errors.gitSshKnownHosts} />
                        </div>
                    </div>
                {/if}
            </SettingsSection>
        {/if}
        {#if sectionProps.showHttpsCredentials}
            <SettingsSection title="HTTPS credentials"
                description="The username and password or access token Coolify uses to clone a private repository from a custom Git host (Azure DevOps, Bitbucket, Gitea, and others) over HTTP(S). Coolify sends them only to the host of the repository URL and never shows the saved password or token.">
                {#snippet actions()}
                    {#if sectionProps.hasGitHttpsPassword && canUpdate}
                        <Button isError loading={busy === 'removeGitHttpsCredential'} onclick={() => run('removeGitHttpsCredential', {}, true)}>
                            Remove credentials
                        </Button>
                    {/if}
                {/snippet}
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="gitHttpsUsername" label="Username" autocomplete="off" disabled={!canUpdate}
                        helper="Some hosts accept any username with an access token (for example Azure DevOps)."
                        bind:value={form.gitHttpsUsername} dirty={isDirty('gitHttpsUsername')} error={errors.gitHttpsUsername} />
                    <Input id="gitHttpsPassword" type="password" label="Password or token" autocomplete="new-password" disabled={!canUpdate}
                        placeholder={sectionProps.hasGitHttpsPassword ? 'Saved. Enter a new value to replace it.' : ''}
                        bind:value={form.gitHttpsPassword} dirty={isDirty('gitHttpsPassword')} error={errors.gitHttpsPassword} />
                </div>
            </SettingsSection>
        {/if}
    </form>

    {#if sectionProps.privateKey}
        <SettingsSection title="Deploy key" description="The SSH key Coolify uses to clone this private repository." flush>
            <div class="data-table">
                <div class="grid grid-cols-[minmax(0,1fr)_7rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <span class="pl-11">Private key</span>
                    <span class="text-right">Selection</span>
                </div>
                <div class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_7rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025] border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                    <div class="flex min-w-0 items-center gap-3">
                        <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                            <Reicon name="keys" class="size-4" />
                        </div>
                        <span class="truncate text-[13px] font-semibold text-black dark:text-fg">{sectionProps.privateKey.name}</span>
                    </div>
                    <div class="flex justify-end"><StatusBadge label="Selected" type="success" /></div>
                </div>
                {#each sectionProps.privateKeys as key (key.id)}
                    <div class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_7rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025] border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                        <div class="flex min-w-0 items-center gap-3">
                            <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                <Reicon name="keys" class="size-4" />
                            </div>
                            <span class="truncate text-[13px] font-semibold text-black dark:text-fg">{key.name}</span>
                        </div>
                        <div class="flex justify-end">
                            <button type="button" onclick={() => run('setPrivateKey', { ...formData(), privateKeyId: key.id }, true)}
                                disabled={busy === 'setPrivateKey'}
                                title="Select {key.name}" aria-label="Select {key.name}"
                                class="icon-button disabled:cursor-wait disabled:opacity-60">
                                {#if busy === 'setPrivateKey'}
                                    <span><Loading compact /><span class="sr-only">Applying {key.name}</span></span>
                                {:else}
                                    <span><Reicon name="link" class="size-3.5" /></span>
                                {/if}
                            </button>
                        </div>
                    </div>
                {/each}
            </div>
        </SettingsSection>
    {:else if canUpdate}
        <SettingsSection title="Git source" description="Switch the Git provider App Coolify uses to clone this repository.">
            <div class="grid gap-2 sm:grid-cols-2">
                {#if sectionProps.currentSource}
                    <div class="relative flex min-h-16 items-center gap-3 rounded-xl border border-coollabs/30 bg-coollabs/[0.06] p-3 ring-1 ring-coollabs/20 dark:border-brand-light/30 dark:bg-brand/[0.12] dark:ring-brand-light/15"
                        aria-current="true">
                        <div class="flex size-9 shrink-0 items-center justify-center rounded-lg border border-coollabs/20 bg-white text-coollabs dark:border-brand-light/20 dark:bg-white/[0.04] dark:text-brand-light">
                            <GitIcon class="w-6 h-6 size-4" git={sectionProps.currentSource.type} />
                        </div>
                        <div class="min-w-0 flex-1">
                            <div class="flex min-w-0 flex-wrap items-center gap-2">
                                <span class="truncate text-[13px] font-semibold text-black dark:text-fg">{sectionProps.currentSource.name}</span>
                                <StatusBadge label="Current" type="success" />
                            </div>
                            <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint">
                                {sectionProps.currentSource.subtitle}
                            </p>
                        </div>
                    </div>
                {/if}

                {#each sectionProps.sources as source (`${source.type}-${source.id}`)}
                    <ModalConfirmation title="Change Git source?" actions={[`Change Git source to ${source.name}`]} buttonFullWidth
                        confirmWithText confirmationText="Change Git Source"
                        confirmationLabel="Enter the text below to confirm changing the Git source."
                        shortConfirmationLabel="Confirmation text" confirmWithPassword={false}
                        onsubmit={async () => { await run('changeSource', { sourceId: source.id, sourceType: source.type }, true); return true; }}>
                        {#snippet trigger()}
                            <button type="button"
                                class="group flex w-full min-h-16 items-center gap-3 rounded-xl border border-neutral-200 bg-white p-3 text-left shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:bg-neutral-50 hover:shadow-md focus-visible:outline-none focus-visible:ring-1 focus-visible:ring-accent dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14] dark:hover:bg-white/[0.05]">
                                <div class="flex size-9 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 transition-colors group-hover:border-neutral-300 group-hover:text-neutral-700 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim dark:group-hover:border-white/[0.12] dark:group-hover:text-fg">
                                    <GitIcon class="w-6 h-6 size-4" git={source.type} />
                                </div>
                                <div class="min-w-0 flex-1">
                                    <span class="block truncate text-[13px] font-semibold text-black dark:text-fg">{source.name}</span>
                                    <span class="mt-0.5 block truncate text-[11px] text-neutral-500 dark:text-fg-faint">{source.subtitle}</span>
                                </div>
                                <Reicon name="arrow-right"
                                    class="size-3.5 shrink-0 text-neutral-300 opacity-0 transition-all group-hover:translate-x-0.5 group-hover:opacity-100 dark:text-fg-faint" />
                            </button>
                        {/snippet}
                    </ModalConfirmation>
                {:else}
                    {#if !sectionProps.currentSource}
                        <div class="col-span-full">
                            <Empty title="No other sources" description="Connect another Git source before moving this application." iconName="sources" size="sm">
                                <AppLink href={sectionProps.sourcesUrl} class="button">Connect source</AppLink>
                            </Empty>
                        </div>
                    {/if}
                {/each}
            </div>
            {#if sectionProps.currentSource && sectionProps.sources.length === 0}
                <p class="mt-3 text-[12px] leading-5 text-neutral-500 dark:text-fg-dim">
                    No other sources available.
                    <AppLink href={sectionProps.sourcesUrl}
                        class="font-medium text-coollabs underline-offset-2 hover:underline dark:text-brand-light">Connect
                        another source</AppLink>
                    to switch providers.
                </p>
            {/if}
        </SettingsSection>
    {/if}
</div>
