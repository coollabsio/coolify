<script lang="ts">
    // The build fields below the branch and the build pack of the cluster Git forms (livewire/project/new/cluster-*.blade.php).
    // A field of another build pack stays in the page, hidden, like x-show: the spacing depends on it.
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import type { ClusterBuild } from './clusterForm';

    let { build = $bindable(), errors, deploymentTarget, composeBuildPack, baseDirectoryName = 'base_directory', baseDirectoryHelper = 'Repository directory used as the build root.' }: {
        build: ClusterBuild;
        errors: Record<string, string>;
        deploymentTarget: string;
        composeBuildPack: string;
        baseDirectoryName?: string;
        baseDirectoryHelper?: string;
    } = $props();

    const compose = $derived(build.build_pack === composeBuildPack);
    const hidden = (shown: boolean): string | undefined => (shown ? undefined : 'display: none;');
</script>

<div style={hidden(build.build_pack === 'dockerfile')}>
    <Input id="dockerfileLocation" label="Dockerfile location" placeholder="Dockerfile" bind:value={build.dockerfileLocation} error={errors.dockerfileLocation}
        helper="Relative to the base directory." />
</div>
<div style={hidden(compose)}>
    <Input id="composeLocation" label="Compose file location" placeholder="/docker-compose.yaml" bind:value={build.composeLocation} error={errors.composeLocation}
        helper="Relative to the base directory. Each service with build: builds its image on a cluster server. Each Compose service becomes an application of one stack." />
</div>
<div style={hidden(compose && deploymentTarget.startsWith('cluster:'))}>
    <Listbox id="stackPlacement" label="Placement" bind:value={build.stackPlacement} error={errors.stackPlacement}
        helper="One server runs every service on one server of the cluster. Spread across the cluster puts each service on the least loaded server. Services that share a volume stay on one server."
        options={[{ value: 'one', label: 'One server' }, { value: 'spread', label: 'Spread across the cluster' }]} />
</div>
<Input id={baseDirectoryName} label="Base directory" placeholder="/" bind:value={build.base_directory} error={errors[baseDirectoryName]}
    helper={baseDirectoryHelper} />
<div style={hidden(build.build_pack === 'static')}>
    <Input id="publishDirectory" label="Publish directory" placeholder="/" bind:value={build.publishDirectory} error={errors.publishDirectory}
        helper="Directory with the files to serve on port 80, relative to the base directory, for example dist. Static only serves files: it does not install packages or run a build. Empty serves the base directory, so every file in it can be downloaded." />
</div>
