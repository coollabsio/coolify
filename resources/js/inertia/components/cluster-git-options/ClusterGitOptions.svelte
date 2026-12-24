<script lang="ts">
    // livewire/project/shared/partials/cluster-git-options.blade.php: the Git options of a cluster application or a Git
    // stack (decision 0033). App\Support\ClusterGitOptions has the server side: `form` is ClusterGitOptions::form(), and
    // the endpoint of `url` reads the same fields with ClusterGitOptions::fromRequest().
    import InstantSettings, { type InstantSetting } from '@/components/resource/InstantSettings.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';

    let { form, url, canUpdate }: {
        form: { isGitSubmodulesEnabled: boolean; isGitLfsEnabled: boolean; isGitShallowCloneEnabled: boolean };
        url: string;
        canUpdate: boolean;
    } = $props();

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
    <InstantSettings {settings} {form} {url} disabled={!canUpdate} />
</SettingsSubsection>
