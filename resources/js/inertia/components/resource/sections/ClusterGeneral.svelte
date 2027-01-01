<script lang="ts">
    // livewire/project/cluster-application/partials/general.blade.php (Sections\ClusterGeneralSection): the General page of
    // a cluster application.
    import { untrack } from 'svelte';
    import FormInput from '@/components/cluster-general/FormInput.svelte';
    import FormTextarea from '@/components/cluster-general/FormTextarea.svelte';
    import RuntimeOptions, { type RuntimeOptionsData } from '@/components/cluster-general/RuntimeOptions.svelte';
    import { SavedForm, type FormValues } from '@/components/cluster-general/savedForm.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            details: FormValues;
            /** Null hides the card: Go has no Domains page yet. */
            domains: { primary: string | null; additional: number; href: string } | null;
            internalHostname: string | null;
            source: 'git' | 'dockerfile' | 'image';
            hasWatchPaths: boolean;
            configuration: FormValues;
            buildPackOptions: ListboxOption[];
            registryCredentialOptions: ListboxOption[];
            /** Null for a service of a stack. */
            runtimeOptions: RuntimeOptionsData | null;
            urls: Record<'details' | 'configuration' | 'runtimeOptions', string>;
        };
    } = $props();

    const details = new SavedForm(untrack(() => sectionProps.details));
    const configuration = new SavedForm(untrack(() => sectionProps.configuration));
    $effect(() => {
        const next = sectionProps;
        untrack(() => {
            details.follow(next.details);
            configuration.follow(next.configuration);
        });
    });

    const readOnly = $derived(!sectionProps.canUpdate);
    const domains = $derived(sectionProps.domains);
    const domainsLabel = $derived(domains?.primary ? 'Manage application domains' : 'Add an application domain');

    const saveDetails = () => details.save(sectionProps.urls.details);
    const saveConfiguration = () => configuration.save(sectionProps.urls.configuration);
</script>

{#snippet registryCredential(helper: string)}
    {#if sectionProps.registryCredentialOptions.length > 0}
        <Listbox id="registryCredentialUuid" label="Registry credential" disabled={readOnly} options={sectionProps.registryCredentialOptions}
            {helper} error={configuration.errors.registryCredentialUuid}
            bind:value={() => String(configuration.values.registryCredentialUuid ?? ''), (value) => (configuration.values.registryCredentialUuid = String(value ?? ''))} />
    {/if}
{/snippet}

<form onsubmit={(event) => { event.preventDefault(); saveDetails(); }} class="flex flex-col gap-6">
    {#if sectionProps.canUpdate}
        <UnsavedBar dirty={details.dirty} saving={details.saving} onsave={saveDetails} />
    {/if}

    <SettingsSection id="cluster-application-details" title="Application details"
        helper="Name the application. Renaming it does not change its internal hostname.">
        <div class="grid gap-4">
            <FormInput form={details} id="name" label="Name" required disabled={readOnly} />
            <FormInput form={details} id="description" label="Description" disabled={readOnly} />
        </div>
    </SettingsSection>
</form>

<SettingsSection id="cluster-application-access" title="Access"
    helper="How this application is reached publicly, and how other workloads in the cluster reach it.">
    {#if domains}
        <SettingsSubsection title="Public access" first>
            <div class="group relative flex items-center gap-3 rounded-lg border border-neutral-200 bg-neutral-50/60 px-4 py-3 transition-colors hover:bg-neutral-100 focus-within:ring-2 focus-within:ring-coollabs/40 dark:border-white/[0.07] dark:bg-white/[0.05] dark:hover:bg-white/[0.08] dark:focus-within:ring-brand-light/40">
                <AppLink class="flex min-w-0 flex-1 items-center gap-3 after:absolute after:inset-0 after:content-[''] focus-visible:outline-none"
                    aria-label={domainsLabel} href={domains.href}>
                    <div class="flex size-9 shrink-0 items-center justify-center rounded-md bg-neutral-200/70 text-neutral-600 dark:bg-white/[0.07] dark:text-fg-dim">
                        <Reicon name="globe" class="size-4" />
                    </div>
                    <div class="min-w-0">
                        <p class="text-sm font-medium text-black dark:text-fg">
                            {#if domains.primary}
                                <span class="block truncate">{domains.primary}</span>
                            {:else}
                                No public domain configured
                            {/if}
                        </p>
                        <p class="text-xs text-neutral-500 dark:text-fg-dim">
                            {#if domains.additional > 0}
                                +{domains.additional} more {domains.additional === 1 ? 'domain' : 'domains'}
                            {:else if !domains.primary}
                                Make this application available from a URL
                            {:else}
                                Served by the ingress servers of the cluster
                            {/if}
                        </p>
                    </div>
                </AppLink>
                <AppLink class="button relative z-10 ml-auto shrink-0" aria-label={domainsLabel} href={domains.href}>
                    {domains.primary ? 'Manage domains' : 'Add domain'}
                    <Reicon name="arrow-right" class="size-4" />
                </AppLink>
            </div>
        </SettingsSubsection>
    {/if}

    <SettingsSubsection title="Internal access" first={!domains}>
        <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
            <CopyInput label="Internal hostname" text={sectionProps.internalHostname ?? 'Pending'} />
        </div>
        <p class="mt-4 border-t border-neutral-200 pt-4 text-sm text-neutral-500 dark:border-white/[0.07] dark:text-fg-dim">
            Internal hostnames are only reachable by other workloads in the cluster.
        </p>
    </SettingsSubsection>
</SettingsSection>

<form onsubmit={(event) => { event.preventDefault(); saveConfiguration(); }} class="flex flex-col gap-6">
    {#if sectionProps.canUpdate}
        <UnsavedBar dirty={configuration.dirty} saving={configuration.saving} onsave={saveConfiguration} />
    {/if}

    <SettingsSection id="cluster-application-build" title="Build & deploy"
        helper="How Coolify deploys the application. Changes create a new revision. Redeploy to apply it.">
        {#if sectionProps.source === 'dockerfile'}
            <p class="text-sm text-neutral-500 dark:text-fg-dim">Deploy builds this Dockerfile on a builder server of the cluster. The build context is empty, so COPY and ADD can only use remote sources.</p>
            <div class="mt-6">
                <FormTextarea form={configuration} id="dockerfile" label="Dockerfile" monacoEditorLanguage="dockerfile" useMonacoEditor
                    rows={6} disabled={readOnly} />
            </div>
        {:else if sectionProps.source === 'git'}
            <div class="mb-5 w-full border-b border-neutral-200 pb-5 dark:border-white/[0.07]">
                <div class="grid gap-4 sm:grid-cols-2">
                    <Listbox id="buildPack" label="Build strategy" required disabled={readOnly} options={sectionProps.buildPackOptions}
                        error={configuration.errors.buildPack}
                        bind:value={() => String(configuration.values.buildPack ?? ''), (value) => (configuration.values.buildPack = String(value ?? ''))} />
                </div>
            </div>
            <div class="grid gap-4 sm:grid-cols-2">
                <FormInput form={configuration} id="baseDirectory" label="Base directory" placeholder="/" disabled={readOnly}
                    helper="Repository directory used as the build root." />
                {#if configuration.values.buildPack === 'static'}
                    <div>
                        <FormInput form={configuration} id="publishDirectory" label="Publish directory" placeholder="/" disabled={readOnly}
                            helper="Directory with the files to serve on port 80, relative to the base directory, for example dist. Static only serves files: it does not install packages or run a build. Empty serves the base directory, so every file in it can be downloaded." />
                    </div>
                {/if}
                {#if configuration.values.buildPack === 'dockerfile'}
                    <div>
                        <FormInput form={configuration} id="dockerfileLocation" label="Dockerfile location" placeholder="Dockerfile"
                            disabled={readOnly} helper="Relative to the base directory." />
                    </div>
                {/if}
            </div>
            {#if sectionProps.hasWatchPaths}
                <div class="pt-4">
                    <FormTextarea form={configuration} id="watchPaths" label="Watch paths" placeholder="src/pages/**" disabled={readOnly}
                        helper="Order-based pattern matching to filter Git webhook deployments, also of previews. Enter one pattern per line. Commas do not separate patterns. Supports wildcards (*, **, ?) and negation (!). Last matching pattern wins. When the provider does not send every changed file, the push deploys. Manual and API deployments ignore watch paths." />
                </div>
            {/if}
        {/if}
        {#if sectionProps.source !== 'image'}
            <SettingsSubsection title="Image registry"
                helper="Each build is stored in the image storage of the cluster. Set an image to also push each build there.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <FormInput form={configuration} id="dockerRegistryImageName" label="Image" placeholder="ghcr.io/your-org/your-app"
                        disabled={readOnly} helper={pushedImageHelper} />
                    <FormInput form={configuration} id="dockerRegistryImageTag" label="Tag" placeholder="latest" disabled={readOnly}
                        helper="The tag of the pushed image. Empty means latest." />
                    {@render registryCredential('The login for the registry of the image. Add one in Keys & Tokens, Registry Credentials.')}
                </div>
            </SettingsSubsection>
        {:else}
            <p class="text-sm text-neutral-500 dark:text-fg-dim">Nothing to build. This application deploys a prebuilt Docker image.</p>
            <SettingsSubsection title="Image">
                <div class="grid gap-4 lg:grid-cols-2">
                    <FormInput form={configuration} id="imageName" label="Image" placeholder="nginx" required disabled={readOnly} />
                    <FormInput form={configuration} id="imageTag" label="Tag" placeholder="latest" disabled={readOnly}
                        helper="Enter a tag (e.g., 'latest', 'v1.2.3') or SHA256 hash (e.g., '59e02939b1bf39f16c93138a28727aec520bb916da021180ae502c61626b3cf0')" />
                    {@render registryCredential('The login for a private image. Add one in Keys & Tokens, Registry Credentials.')}
                </div>
            </SettingsSubsection>
        {/if}
    </SettingsSection>

    <SettingsSection id="cluster-application-container" title="Container"
        helper="Options applied to the container when it starts. Changes create a new revision. Redeploy to apply it.">
        <FormInput form={configuration} id="startCommand" label="Start command" placeholder={'nginx -g "daemon off;"'} disabled={readOnly}
            helper="Overrides the image command. Use double quotes for arguments with spaces. Leave empty to use the image default." />
    </SettingsSection>
</form>

{#if sectionProps.runtimeOptions}
    <RuntimeOptions options={sectionProps.runtimeOptions} url={sectionProps.urls.runtimeOptions} canUpdate={sectionProps.canUpdate} />
{/if}

{#snippet pushedImageHelper()}
    Empty means it won't push the image to a docker registry. Pre-tag the image with your registry url if you want to push it to a private registry (default: Dockerhub). <br><br>Example: ghcr.io/myimage
{/snippet}
