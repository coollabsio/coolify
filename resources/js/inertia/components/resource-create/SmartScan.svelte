<script lang="ts">
    // livewire/project/new/partials/smart-scan-summary.blade.php and env-import-modal.blade.php: the Smart Scan result
    // inside the build configuration (the build pack, the Dockerfile port, and the env file import). When the scan finds
    // coolify.json, the user chooses between the file and the manual settings, and the file card replaces the scan list.
    import Callout from '@/components/ui/Callout.svelte';
    import ExperimentalIcon from '@/components/ui/ExperimentalIcon.svelte';
    import PlanGroups from '@/components/project-config/PlanGroups.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import CheckpointItem from '@/components/server/CheckpointItem.svelte';
    import type { ConfigSource, RepositoryForm } from './repositoryForm.svelte';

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

    const configSources: { value: ConfigSource; title: string; description: string }[] = [
        { value: 'template', title: 'Use coolify.json', description: 'Create the resources with the settings of the file. You edit them in Coolify after that.' },
        { value: 'file', title: 'Config as code', description: 'The file manages the resources. Each push to the branch updates them.' },
        { value: 'manual', title: 'Configure manually', description: 'Set the build pack and settings below. The file is not used.' },
    ];
    const planErrors = $derived(form.configPlan?.errors ?? []);
</script>

{#if form.detectedConfigFile}
    <div role="radiogroup" aria-label="How to create the resources" class="grid gap-2 sm:grid-cols-3">
        {#each configSources as source (source.value)}
            {@const selected = form.configSource === source.value}
            <label class={[
                'flex cursor-pointer items-start gap-3 rounded-[10px] border px-4 py-3 transition-colors duration-150',
                selected
                    ? 'border-coollabs bg-coollabs/[0.04] dark:border-brand-light/60 dark:bg-brand-light/[0.06]'
                    : 'border-neutral-200 hover:border-neutral-300 dark:border-white/[0.08] dark:hover:border-white/[0.16]',
            ]}>
                <input type="radio" name="configSource" value={source.value} checked={selected} class="peer sr-only"
                    onchange={() => {
                        form.configSource = source.value;
                        void form.updatedConfigSource();
                    }}>
                <span class={[
                    'mt-0.5 flex size-4 shrink-0 items-center justify-center rounded-full border transition-colors duration-150 peer-focus-visible:ring-2 peer-focus-visible:ring-coollabs/40',
                    selected ? 'border-coollabs dark:border-brand-light' : 'border-neutral-300 dark:border-white/20',
                ]}>
                    {#if selected}
                        <span class="size-2 rounded-full bg-coollabs dark:bg-brand-light"></span>
                    {/if}
                </span>
                <span class="flex min-w-0 flex-col gap-0.5">
                    <span class="flex items-center gap-2 text-[13px] font-medium text-black dark:text-fg">
                        {source.title}
                        {#if source.value !== 'manual'}
                            <ExperimentalIcon label="Beta" class="shrink-0" />
                        {/if}
                    </span>
                    <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{source.description}</span>
                </span>
            </label>
        {/each}
    </div>
{/if}

{#if form.usesConfigFile}
    <div class="overflow-hidden rounded-[10px] border border-neutral-200 dark:border-white/[0.08]">
        <div class="flex min-h-10 items-center justify-between gap-3 border-b border-neutral-200 py-1.5 pr-1.5 pl-4 dark:border-white/[0.08]">
            <p class="flex min-w-0 items-center gap-2 text-[13px]">
                <Reicon name="file-content" class="size-3.5 shrink-0 text-neutral-400 dark:text-fg-faint" />
                <code class="truncate font-medium text-black dark:text-fg">{form.configPlan?.link.file_path ?? form.detectedConfigFile}</code>
            </p>
            <Button onclick={onscan} loading={form.scanning}>
                <Reicon name="search" class="size-3.5" />
                Scan again
            </Button>
        </div>

        {#if form.scanning || form.planning}
            <div>
                <CheckpointItem status="running" title="Reading coolify.json"
                    description="Coolify reads the file and plans the resources for this environment." />
            </div>
        {:else}
            <div>
                {#if form.configPlanError}
                    <CheckpointItem status="error" title="Could not plan the file" description={form.configPlanError} />
                {:else if form.configPlan && planErrors.length > 0}
                    <CheckpointItem status="error" title="The file has {planErrors.length} {plural(planErrors.length, 'error')}"
                        description="Fix the file on the branch, then scan again." />
                    <ul class="space-y-1 border-t border-neutral-200 px-4 py-3 text-[12px] dark:border-white/[0.06]">
                        {#each planErrors as error, index (index)}
                            <li><code class="text-red-600 dark:text-red-400">{error.path || '(file)'}</code> {error.message}</li>
                        {/each}
                    </ul>
                {:else if form.configPlan}
                    <p class="px-4 pt-3 pb-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                        {form.configSource === 'template' ? 'Coolify creates:' : 'Creating this environment from the file adds:'}
                    </p>
                    <PlanGroups groups={form.configPlan.groups} compact />
                {:else}
                    <CheckpointItem icon="file-content" title="Plan not loaded"
                        description="Show the plan to see the resources that the file creates." />
                {/if}
            </div>
        {/if}

        {#if form.configPlan && planErrors.length === 0 && form.configSource === 'template'}
            <div class="border-t border-neutral-200 px-4 py-3 text-[12px] text-neutral-500 dark:border-white/[0.06] dark:text-fg-dim">
                Nothing deploys yet. Set the values that the file needs, then deploy. Later changes of the file do not change these resources.
                {#if !form.canCreateFromConfigFile}
                    <span class="mt-1 block text-amber-600 dark:text-amber-400">You cannot create resources in this environment.</span>
                {/if}
            </div>
        {:else if form.configPlan && planErrors.length === 0}
            <div class="flex flex-col gap-2 border-t border-neutral-200 p-3 dark:border-white/[0.06]">
                <Callout type="warning" title="Protect the branch">
                    Anyone who can push to <code>{form.configPlan.link.branch}</code> of
                    <code>{form.configPlan.link.repository}</code> can change these resources and use the team's shared variables.
                </Callout>
                {#if !form.canLinkConfigFile}
                    <Callout type="danger" title="Team admin needed">
                        Only a team admin can link coolify.json. Ask an admin, or configure it manually.
                    </Callout>
                {/if}
            </div>
        {/if}
    </div>
{:else}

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
{/if}
