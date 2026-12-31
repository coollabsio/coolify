<script lang="ts">
    // livewire/project/shared/partials/cluster-git-options.blade.php: the Git options of a cluster application or a Git
    // stack (decision 0033). App\Support\ClusterGitOptions has the server side: `form` is ClusterGitOptions::form(), and
    // the endpoint of `url` reads the same fields with ClusterGitOptions::fromRequest().
    import { untrack } from 'svelte';
    import InstantSettings, { type InstantSetting } from '@/components/resource/InstantSettings.svelte';
    import { configurationChangedReload, sectionRequest } from '@/components/resource/section';
    import Button from '@/components/ui/Button.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    let { form, url, canUpdate }: {
        form: {
            isGitSubmodulesEnabled: boolean;
            isGitLfsEnabled: boolean;
            isGitShallowCloneEnabled: boolean;
            /** Only for a stack that uses SSH or has saved host keys. */
            gitSshKnownHosts?: string;
        };
        url: string;
        canUpdate: boolean;
    } = $props();

    let gitSshKnownHosts = $state(untrack(() => form.gitSshKnownHosts ?? ''));
    let savedHostKeys = $state(untrack(() => form.gitSshKnownHosts ?? ''));
    let hostKeyErrors = $state<Record<string, string>>({});
    let savingHostKeys = $state(false);
    const hostKeysDirty = $derived(gitSshKnownHosts !== savedHostKeys);
    const optionForm = $derived({
        isGitSubmodulesEnabled: form.isGitSubmodulesEnabled,
        isGitLfsEnabled: form.isGitLfsEnabled,
        isGitShallowCloneEnabled: form.isGitShallowCloneEnabled,
    });

    // The page polls its props. Follow new keys when the user did not edit the field, so keys saved by a deployment show.
    $effect(() => {
        const next = form.gitSshKnownHosts ?? '';
        untrack(() => {
            if (gitSshKnownHosts === savedHostKeys && next !== savedHostKeys) {
                gitSshKnownHosts = next;
                savedHostKeys = next;
            }
        });
    });

    async function saveHostKeys(): Promise<void> {
        if (savingHostKeys) {
            return;
        }
        savingHostKeys = true;
        const value = gitSshKnownHosts.trim();
        const result = await sectionRequest(url, {
            isGitSubmodulesEnabled: form.isGitSubmodulesEnabled,
            isGitLfsEnabled: form.isGitLfsEnabled,
            isGitShallowCloneEnabled: form.isGitShallowCloneEnabled,
            gitSshKnownHosts: value,
            loadedGitSshKnownHosts: savedHostKeys,
        }, { reload: configurationChangedReload });
        savingHostKeys = false;
        hostKeyErrors = result.errors;
        if (result.ok) {
            gitSshKnownHosts = value;
            savedHostKeys = value;
        }
    }

    const settings: InstantSetting[] = [
        {
            field: 'isGitSubmodulesEnabled',
            label: 'Submodules',
            helper: 'Allow Git submodules during the build process. Submodules accept only https and ssh URLs.',
            options: [[true, 'Clone submodules'], [false, 'Skip submodules']],
        },
        {
            field: 'isGitLfsEnabled',
            label: 'Git LFS',
            helper: 'Allow Git LFS during the build process. A failed Git LFS pull fails the build. Disabled keeps the LFS pointer files.',
            options: [[true, 'Enabled'], [false, 'Disabled']],
        },
        {
            field: 'isGitShallowCloneEnabled',
            label: 'Clone depth',
            helper: 'Shallow cloning (--depth=1) speeds up deployments by only fetching the latest commit, useful for large repositories.',
            options: [[false, 'Full history'], [true, 'Shallow clone (latest commit only)']],
        },
    ];
</script>

<SettingsSubsection id="advanced-git-section" title="Git"
    helper="Options applied while cloning the repository during builds. The next build uses them.">
    <InstantSettings {settings} form={optionForm} {url} disabled={!canUpdate} />
    {#if form.gitSshKnownHosts !== undefined}
        <form onsubmit={(event) => { event.preventDefault(); void saveHostKeys(); }} class="mt-4">
            <Textarea id="gitSshKnownHosts" rows={4} label="SSH host keys" readonly={!canUpdate}
                helper="One line for each key: host key-type key. Use [host]:port for a custom SSH port. Coolify saves the key of the first connection, and stops a build when the key changes. Empty the field to trust the next key. GitHub and Bitbucket Cloud use their published keys and cannot be added here."
                placeholder="[git.example.com]:2222 ssh-ed25519 AAAA..." bind:value={gitSshKnownHosts}
                dirty={hostKeysDirty} error={hostKeyErrors.gitSshKnownHosts} />
            {#if canUpdate}
                <div class="mt-3 flex justify-end">
                    <Button type="submit" isHighlighted loading={savingHostKeys} disabled={!hostKeysDirty}>Save host keys</Button>
                </div>
            {/if}
        </form>
    {/if}
</SettingsSubsection>
