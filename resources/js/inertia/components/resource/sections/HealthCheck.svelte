<script lang="ts">
    // livewire/project/shared/health-checks.blade.php (Sections\HealthCheckSection): the healthcheck of an application.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import SettingsSubsection from '@/components/ui/SettingsSubsection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type HealthCheckForm = {
        healthCheckEnabled: boolean;
        healthCheckType: string;
        healthCheckCommand: string | null;
        healthCheckMethod: string;
        healthCheckScheme: string;
        healthCheckHost: string;
        healthCheckPort: string | number | null;
        healthCheckPath: string;
        healthCheckReturnCode: string | number;
        healthCheckResponseText: string | null;
        healthCheckInterval: string | number;
        healthCheckTimeout: string | number;
        healthCheckRetries: string | number;
        healthCheckStartPeriod: string | number;
        customHealthcheckFound: boolean;
    };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: { canUpdate: boolean; healthcheckSource: 'image' | 'Dockerfile'; form: HealthCheckForm; urls: { save: string; toggle: string } };
    } = $props();

    const sourceTitle = $derived(sectionProps.healthcheckSource.charAt(0).toUpperCase() + sectionProps.healthcheckSource.slice(1));

    // svelte-ignore state_referenced_locally
    let form = $state<HealthCheckForm>({ ...sectionProps.form });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<HealthCheckForm>({ ...sectionProps.form });
    let saving = $state(false);
    let toggling = $state(false);
    let errors = $state<Partial<Record<keyof HealthCheckForm, string>>>({});

    $effect.pre(() => {
        const next = sectionProps.form;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof HealthCheckForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof HealthCheckForm)[]).some(isDirty));
    const disabled = $derived(!sectionProps.canUpdate);
    // The configuration checker of the layout compares the saved healthcheck (Livewire configurationChanged).
    const reload = ['sectionProps', 'layout'];

    /** A failed validation answers `fieldErrors` (shown under the fields) and keeps the input; a save reloads. */
    async function send(url: string): Promise<void> {
        const result = await sectionRequest<{ fieldErrors?: Partial<Record<keyof HealthCheckForm, string>> }>(url, { ...form }, { reload: [] });
        errors = result.body?.fieldErrors ?? {};
        if (result.ok && !result.body?.fieldErrors) {
            router.reload({ only: reload });
        }
    }

    async function save(): Promise<void> {
        saving = true;
        await send(sectionProps.urls.save);
        saving = false;
    }

    async function toggle(): Promise<true> {
        toggling = true;
        await send(sectionProps.urls.toggle);
        toggling = false;

        return true;
    }

    const typeOptions: ListboxOption[] = [
        { value: 'http', label: 'HTTP request' },
        { value: 'cmd', label: 'Container command' },
    ];
    const methodOptions: ListboxOption[] = ['GET', 'HEAD', 'POST', 'OPTIONS'].map((method) => ({ value: method, label: method }));
    const schemeOptions: ListboxOption[] = [
        { value: 'http', label: 'HTTP' },
        { value: 'https', label: 'HTTPS' },
    ];
</script>

{#snippet actions()}
    {#if !snapshot.healthCheckEnabled}
        <ModalConfirmation disabled={disabled} authDisabled={disabled}
            title="Enable healthcheck?" buttonTitle="Enable"
            actions={['Enable healthcheck for this resource.']}
            step2ButtonText="Enable healthcheck" confirmWithText={false} confirmWithPassword={false} isHighlightedButton
            onsubmit={toggle}>
            {#snippet warningMessage()}
                If the healthcheck fails, your application will become inaccessible. Review the <a href="https://coolify.io/docs/knowledge-base/health-checks" target="_blank" class="underline text-white">Healthchecks guide</a> before continuing.
            {/snippet}
        </ModalConfirmation>
    {:else}
        <Button authDisabled={disabled} disabled={disabled} loading={toggling} onclick={toggle}>
            Disable
        </Button>
    {/if}
{/snippet}

<form onsubmit={(event) => { event.preventDefault(); save(); }} class="application-settings-form flex flex-col gap-6">
    <UnsavedBar dirty={formDirty} {saving} onsave={save} />

    <SettingsSection id="healthcheck-configuration-section" title="Healthcheck" {actions}
        helper="Define how Coolify determines whether this application is ready to receive traffic.">
        {#if snapshot.customHealthcheckFound}
            <div class="mb-4">
                {#if snapshot.healthCheckEnabled}
                    <Callout type="warning" title={`${sourceTitle} HEALTHCHECK replaced`}>
                        This healthcheck replaces the HEALTHCHECK from the {sectionProps.healthcheckSource}. Disable it to use the
                        {sectionProps.healthcheckSource} HEALTHCHECK again.
                    </Callout>
                {:else}
                    <Callout type="info" title={`${sourceTitle} HEALTHCHECK in use`}>
                        The application uses the HEALTHCHECK from its {sectionProps.healthcheckSource}. Enabling this healthcheck replaces it.
                    </Callout>
                {/if}
            </div>
        {/if}

        <div class="max-w-xs">
            <Listbox id="healthCheckType" label="Check type" required options={typeOptions} {disabled}
                bind:value={form.healthCheckType} error={errors.healthCheckType} />
        </div>
        {#if form.healthCheckType === 'http'}
            <div>
                <SettingsSubsection id="healthcheck-request-section" title="HTTP request"
                    helper="Coolify sends this request from inside the container and evaluates the response.">
                    <div class="grid gap-4 md:grid-cols-2 lg:grid-cols-4">
                        <Listbox id="healthCheckMethod" label="Method" required options={methodOptions} {disabled}
                            bind:value={form.healthCheckMethod} error={errors.healthCheckMethod} />
                        <Listbox id="healthCheckScheme" label="Scheme" required options={schemeOptions} {disabled}
                            bind:value={form.healthCheckScheme} error={errors.healthCheckScheme} />
                        <Input id="healthCheckHost" {disabled} placeholder="localhost" label="Host" required
                            bind:value={form.healthCheckHost} error={errors.healthCheckHost} dirty={isDirty('healthCheckHost')} />
                        <Input id="healthCheckPort" {disabled} type="number" helper="Uses the first exposed port when empty." placeholder="80"
                            label="Port" bind:value={form.healthCheckPort} error={errors.healthCheckPort} dirty={isDirty('healthCheckPort')} />
                    </div>
                    <div class="mt-4 grid gap-4 md:grid-cols-[minmax(0,1fr)_10rem]">
                        <Input id="healthCheckPath" {disabled} placeholder="/health" label="Path" required
                            bind:value={form.healthCheckPath} error={errors.healthCheckPath} dirty={isDirty('healthCheckPath')} />
                        <Input id="healthCheckReturnCode" {disabled} type="number" placeholder="200"
                            helper="Any 2xx or 3xx response always passes. Set a 4xx or 5xx code (for example 401) to also pass that response." label="Expected code" required
                            bind:value={form.healthCheckReturnCode} error={errors.healthCheckReturnCode} dirty={isDirty('healthCheckReturnCode')} />
                    </div>
                    <div class="mt-4">
                        <Input id="healthCheckResponseText" {disabled} placeholder="OK" label="Expected response text"
                            helper="The response body must contain this text. Leave empty to check only the response code. A HEAD response has no body, so HEAD does not check the text."
                            bind:value={form.healthCheckResponseText} error={errors.healthCheckResponseText} dirty={isDirty('healthCheckResponseText')} />
                    </div>
                </SettingsSubsection>
            </div>
        {:else}
            <div>
                <SettingsSubsection id="healthcheck-command-section" title="Container command"
                    helper="The command must exit with code 0 for the container to be considered healthy.">
                    <Callout type="warning" title="Shell operators are not supported">
                        The command runs directly inside the container. Operators such as ;, |, &amp;, $, &gt;, and &lt;
                        are blocked.
                    </Callout>
                    <div class="mt-4">
                        <Input id="healthCheckCommand" {disabled} label="Command" placeholder="pg_isready -U postgres"
                            helper="Use a single executable command without shell expansion."
                            required={form.healthCheckType === 'cmd'}
                            bind:value={form.healthCheckCommand} error={errors.healthCheckCommand} dirty={isDirty('healthCheckCommand')} />
                    </div>
                </SettingsSubsection>
            </div>
        {/if}

        <SettingsSubsection id="healthcheck-timing-section" title="Timing and retries"
            helper="Control how quickly healthchecks start, repeat, and fail.">
            <div class="grid gap-4 sm:grid-cols-2 lg:grid-cols-4">
                <Input id="healthCheckInterval" {disabled} min="1" type="number" placeholder="30" label="Interval (seconds)" required
                    bind:value={form.healthCheckInterval} error={errors.healthCheckInterval} dirty={isDirty('healthCheckInterval')} />
                <Input id="healthCheckTimeout" {disabled} min="1" type="number" placeholder="30" label="Timeout (seconds)" required
                    bind:value={form.healthCheckTimeout} error={errors.healthCheckTimeout} dirty={isDirty('healthCheckTimeout')} />
                <Input id="healthCheckRetries" {disabled} min="1" type="number" placeholder="3" label="Retries" required
                    bind:value={form.healthCheckRetries} error={errors.healthCheckRetries} dirty={isDirty('healthCheckRetries')} />
                <Input id="healthCheckStartPeriod" {disabled} min="1" type="number" placeholder="30" label="Start period (seconds)" required
                    bind:value={form.healthCheckStartPeriod} error={errors.healthCheckStartPeriod} dirty={isDirty('healthCheckStartPeriod')} />
            </div>
        </SettingsSubsection>
    </SettingsSection>
</form>
