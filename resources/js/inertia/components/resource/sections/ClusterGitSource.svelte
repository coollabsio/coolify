<script lang="ts">
    // livewire/project/cluster-application/git-source.blade.php (Sections\ClusterGitSourceSection): the repository,
    // branch, commit, and credential of a Git cluster application. A preview and a stack service show the source of
    // their parent, read-only.
    import { untrack } from 'svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import ExternalLink from '@/components/ui/ExternalLink.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { configurationChangedReload, sectionRequest, type SectionResource } from '../section';

    type SourceIdField = 'githubAppId' | 'gitlabAppId' | 'giteaAppId' | 'privateKeyId';
    type Form = { gitRepository: string; gitBranch: string; gitCommitSha: string; gitSshKnownHosts: string; sourceKind: string } & Record<SourceIdField, number | null>;
    type Kind = { value: string; label: string; description: string; field: SourceIdField; options: ListboxOption[]; emptyText: string };
    type Props = { parent: { isPreview: boolean; repository: string | null; ref: string | null } } | {
        parent: null;
        canUpdate: boolean;
        form: Form;
        links: { repository: string | null; commits: string | null };
        kinds: Kind[];
        url: string;
    };

    let { sectionProps }: { resource: SectionResource; sectionProps: Props } = $props();

    const emptyForm: Form = { gitRepository: '', gitBranch: '', gitCommitSha: '', gitSshKnownHosts: '', sourceKind: 'public', githubAppId: null, gitlabAppId: null, giteaAppId: null, privateKeyId: null };
    const savedForm = (): Form => ({ ...(sectionProps.parent ? emptyForm : sectionProps.form) });
    let form = $state<Form>(savedForm());
    let snapshot = $state<Form>(savedForm());
    let errors = $state<Record<string, string>>({});
    let saving = $state(false);

    $effect.pre(() => {
        const next = savedForm();
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof Form): boolean => form[field] !== snapshot[field];
    const dirty = $derived((Object.keys(form) as (keyof Form)[]).some(isDirty));

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        if (sectionProps.parent) {
            return;
        }
        saving = true;
        const result = await sectionRequest(sectionProps.url, { ...form }, { reload: configurationChangedReload });
        saving = false;
        errors = result.errors;
    }
</script>

<div class="application-settings-form flex flex-col gap-6">
    {#if sectionProps.parent}
        {@const parent = sectionProps.parent}
        <SettingsSection id="cluster-application-git-repository" title="Repository"
            description={parent.isPreview ? 'A preview builds the pull request of its application, with the source of its application.' : 'A service of a stack builds from the Git source of its stack.'}>
            <div class="grid gap-4 lg:grid-cols-2">
                <CopyInput label="Repository" text={parent.repository} />
                <CopyInput label={parent.isPreview ? 'Pull request ref' : 'Branch'} text={parent.ref} />
            </div>
        </SettingsSection>
    {:else}
        {@const { canUpdate, links, kinds } = sectionProps}
        {#snippet linkActions()}
            <div class="flex flex-wrap items-center gap-2">
                {#if links.repository}
                    <a target="_blank" rel="noopener noreferrer" class="button" href={links.repository}>
                        Repository
                        <ExternalLink />
                    </a>
                {/if}
                {#if links.commits}
                    <a target="_blank" rel="noopener noreferrer" class="button" href={links.commits}>
                        Commits
                        <ExternalLink />
                    </a>
                {/if}
            </div>
        {/snippet}
        <form onsubmit={submit} class="flex flex-col gap-6">
            {#if canUpdate}
                <UnsavedBar {dirty} {saving} onsave={submit} />
            {/if}

            <SettingsSection id="cluster-application-git-repository" title="Repository" actions={links.repository || links.commits ? linkActions : undefined}
                description="The Git repository, branch, and commit that a deploy builds on a builder server of the cluster.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="gitRepository" label="Repository" required placeholder="https://github.com/coollabsio/coolify-example" disabled={!canUpdate}
                        helper="An https:// URL for a public repository or an App source (on the host of the source), an SSH URL (git@host:owner/repo.git) for a deploy key. A new repository removes the previews of the old one."
                        bind:value={form.gitRepository} dirty={isDirty('gitRepository')} error={errors.gitRepository} />
                    <Input id="gitBranch" label="Branch" placeholder="main" required disabled={!canUpdate}
                        bind:value={form.gitBranch} dirty={isDirty('gitBranch')} error={errors.gitBranch} />
                    <Input id="gitCommitSha" label="Commit SHA" placeholder="Latest commit of the branch" disabled={!canUpdate}
                        helper="A full commit SHA to build on each manual and API deploy. Empty builds the latest commit of the branch. A push webhook always builds its pushed commit."
                        bind:value={form.gitCommitSha} dirty={isDirty('gitCommitSha')} error={errors.gitCommitSha} />
                </div>
            </SettingsSection>

            <SettingsSection id="cluster-application-git-credential" title="Source"
                description="How the builder reads the repository. Saving reads the branch with this source first. Cluster builds need an https:// source URL, so sources with an http:// URL are not listed.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <Listbox id="sourceKind" label="Source" required disabled={!canUpdate} bind:value={form.sourceKind} error={errors.sourceKind}
                        options={[{ value: 'public', label: 'Public repository', description: 'No credential' },
                            ...kinds.map(({ value, label, description }) => ({ value, label, description }))]} />
                    {#each kinds as kind (kind.value)}
                        {#if form.sourceKind === kind.value}
                            <div>
                                <Listbox id={kind.field} label={kind.label} disabled={!canUpdate} bind:value={form[kind.field]}
                                    options={kind.options} emptyText={kind.emptyText} error={errors[kind.field]} />
                            </div>
                        {/if}
                    {/each}
                    {#if form.sourceKind === 'deploy-key' || form.gitSshKnownHosts}
                        <div class="lg:col-span-2">
                            <Textarea id="gitSshKnownHosts" rows={4} label="SSH host keys" disabled={!canUpdate}
                                helper="One line for each key: host key-type key. Use [host]:port for a custom SSH port. Coolify saves the key of the first connection, and stops a build when the key changes. Empty the field to trust the next key. GitHub and Bitbucket Cloud use their published keys and cannot be added here."
                                placeholder="[git.example.com]:2222 ssh-ed25519 AAAA..." bind:value={form.gitSshKnownHosts}
                                dirty={isDirty('gitSshKnownHosts')} error={errors.gitSshKnownHosts} />
                        </div>
                    {/if}
                </div>
            </SettingsSection>
        </form>
    {/if}
</div>
