<script lang="ts">
    // livewire/project/new/partials/smart-scan-summary.blade.php and env-import-modal.blade.php: the Smart Scan result
    // inside the build configuration (the build pack, the Dockerfile port, and the env file import).
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CheckpointItem from '@/components/server/CheckpointItem.svelte';
    import type { RepositoryForm } from './repositoryForm.svelte';

    let { form, onscan }: { form: RepositoryForm; onscan: () => void } = $props();

    const buildPackLabels: Record<string, string> = { dockercompose: 'Docker Compose', dockerfile: 'Dockerfile' };
    const plural = (count: number, word: string): string => (count === 1 ? word : word + 's');
    const suggestedFile = $derived(form.suggestedBuildPack === 'dockercompose'
        ? (form.detectedDockerComposeFiles[0] ?? null)
        : form.suggestedBuildPack === 'dockerfile' ? (form.detectedDockerfiles[0] ?? null) : null);
    const nestedFiles = $derived([
        form.detectedDockerfiles.length ? `${form.detectedDockerfiles.length} ${plural(form.detectedDockerfiles.length, 'Dockerfile')}` : null,
        form.detectedDockerComposeFiles.length ? `${form.detectedDockerComposeFiles.length} ${plural(form.detectedDockerComposeFiles.length, 'Compose file')}` : null,
    ].filter(Boolean).join(' and '));
    const showPort = $derived(form.detectionRan && form.build_pack === 'dockerfile' && form.selectedDockerfile !== null && form.detectedDockerfiles.includes(form.selectedDockerfile));
    const variableCount = $derived(Object.keys(form.envExampleVars).length);

    let modalOpen = $state(false);
</script>

<div class="overflow-hidden rounded-[10px] border border-neutral-200 dark:border-white/[0.08]">
    <div class="flex min-h-10 items-center justify-between gap-3 border-b border-neutral-200 py-1.5 pr-1.5 pl-4 dark:border-white/[0.08]">
        <p class="text-[10px] font-semibold uppercase tracking-[0.08em] text-neutral-400 dark:text-fg-faint">
            Smart Scan
        </p>
        <Button onclick={onscan} loading={form.scanning}>
            <Reicon name="search" class="size-3.5" />
            {form.detectionRan ? 'Scan again' : 'Scan repository'}
        </Button>
    </div>

    {#if form.scanning}
        <div>
            <CheckpointItem status="running" title="Scanning the repository"
                description="Looking for Dockerfiles, Compose files, and env files." />
        </div>
    {:else}
        <div class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
            {#if !form.detectionRan}
                <CheckpointItem icon="search" title="Not scanned yet"
                    description="Scan the repository to find Dockerfiles, Compose files, and env files." />
            {:else if form.detectionFailed}
                <CheckpointItem status="error" title="Could not read the repository"
                    description="Check the repository access and the branch, or select the build pack manually." />
            {:else if form.suggestedBuildPack}
                <CheckpointItem status="success"
                    title="{buildPackLabels[form.suggestedBuildPack]} {form.build_pack === form.suggestedBuildPack ? 'selected' : 'suggested'}"
                    description="Found {suggestedFile} in the base directory." />
            {:else if nestedFiles !== ''}
                <CheckpointItem icon="brain" title="Found {nestedFiles} in subdirectories" />
            {:else}
                <CheckpointItem icon="brain" title="No Dockerfile or Compose file found"
                    description="Select the build pack that fits the repository." />
            {/if}

            {#if showPort}
                {#if form.detectedPort}
                    <CheckpointItem status="success" title="Port {form.detectedPort}"
                        description="From EXPOSE in {form.selectedDockerfile}." />
                {:else}
                    <CheckpointItem icon="globe" title="Port {form.port}"
                        description="{form.selectedDockerfile} has no EXPOSE instruction, so the default port is used." />
                {/if}
            {/if}

            {#if form.detectionRan && variableCount > 0}
                <div class="flex items-center justify-between gap-3 pr-4">
                    <CheckpointItem status={form.envImported ? 'success' : 'idle'} icon="variables"
                        title={form.selectedEnvFile ?? ''}
                        description="{variableCount} {plural(variableCount, 'variable')}{form.envImported ? ', imported when you continue' : ''}." />
                    <ModalInput title="Import environment variables" bind:open={modalOpen}
                        subtitle="The variables are added to the application when you continue.">
                        {#snippet content()}
                            <Button>{form.envImported ? 'Edit' : 'Review'}</Button>
                        {/snippet}

                        <div class="flex flex-col gap-4">
                            {#if form.detectedEnvFiles.length > 1}
                                <Listbox id="selectedEnvFile" label="Env file" value={form.selectedEnvFile}
                                    options={form.detectedEnvFiles.map((file) => ({ value: file, label: file }))}
                                    onchange={(value) => {
                                        form.selectedEnvFile = String(value);
                                        form.updatedSelectedEnvFile();
                                    }} />
                            {/if}
                            <div class="flex flex-col gap-2">
                                {#each Object.keys(form.envExampleVars) as key (`${form.selectedEnvFile}-${key}`)}
                                    <div class="grid grid-cols-1 items-center gap-1 sm:grid-cols-[minmax(0,1fr)_minmax(0,2fr)] sm:gap-3">
                                        <span class="truncate font-mono text-[13px] text-neutral-600 dark:text-fg-dim" title={key}>{key}</span>
                                        <Input id="envExampleVars.{key}" bind:value={form.envExampleVars[key]} />
                                    </div>
                                {/each}
                            </div>
                        </div>

                        {#snippet footer()}
                            {#if form.envImported}
                                <Button onclick={() => {
                                    form.clearEnvVars();
                                    modalOpen = false;
                                }}>Remove import</Button>
                            {/if}
                            <Button isHighlighted onclick={() => {
                                form.confirmEnvImport();
                                modalOpen = false;
                            }}>
                                {form.envImported ? 'Update' : 'Import'} {variableCount} {plural(variableCount, 'variable')}
                            </Button>
                        {/snippet}
                    </ModalInput>
                </div>
            {/if}
        </div>
    {/if}
</div>
