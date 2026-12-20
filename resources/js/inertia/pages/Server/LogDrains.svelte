<script lang="ts" module>
    /** SaveServerLogDrains::LEGACY_FIELDS (the flat log drain fields; the server stores them as logdrain_type and logdrain_config). */
    export type LogDrainsForm = {
        isLogDrainNewRelicEnabled: boolean;
        logDrainNewRelicLicenseKey: string | null;
        logDrainNewRelicBaseUri: string | null;
        isLogDrainAxiomEnabled: boolean;
        logDrainAxiomDatasetName: string | null;
        logDrainAxiomApiKey: string | null;
        logDrainAxiomDomain: string | null;
        isLogDrainCustomEnabled: boolean;
        logDrainCustomConfig: string | null;
        logDrainCustomConfigParser: string | null;
        isLogDrainCloudwatchEnabled: boolean;
        logDrainCloudwatchRegion: string | null;
        logDrainCloudwatchGroup: string | null;
        logDrainCloudwatchStreamPrefix: string | null;
    };
</script>

<script lang="ts">
    // livewire/server/log-drains.blade.php (Livewire\Server\LogDrains). Save posts the whole form (submit()); a status
    // listbox posts it at once (instantSave(), which starts or stops the log drain service). The server answers with
    // the page, whose `form` prop is the form after the request, like the Livewire properties.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    type EnabledField = 'isLogDrainNewRelicEnabled' | 'isLogDrainAxiomEnabled' | 'isLogDrainCustomEnabled' | 'isLogDrainCloudwatchEnabled';

    let { serverLayout, isFunctional, canUpdate, drainActive, form: serverForm, urls, errors = {} }: {
        serverLayout: ServerLayoutData;
        isFunctional: boolean;
        canUpdate: boolean;
        /** Server::isLogDrainEnabled() (saved state): the fields are read-only while a drain runs. */
        drainActive: boolean;
        form: LogDrainsForm;
        urls: { submit: string; instant: string };
        errors?: Partial<Record<keyof LogDrainsForm, string>>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<LogDrainsForm>({ ...serverForm });
    // svelte-ignore state_referenced_locally
    let snapshot = $state<LogDrainsForm>({ ...serverForm });
    let saving = $state(false);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof LogDrainsForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof LogDrainsForm)[]).some(isDirty));

    function post(url: string): void {
        const sent = { ...form };
        snapshot = sent;
        saving = true;
        router.post(url, sent, {
            preserveScroll: true,
            preserveState: true,
            onFinish: () => (saving = false),
        });
    }

    const statusOptions: ListboxOption[] = [
        { value: 'false', label: 'Disabled' },
        { value: 'true', label: 'Enabled' },
    ];

    const enabledFields: EnabledField[] = ['isLogDrainNewRelicEnabled', 'isLogDrainAxiomEnabled', 'isLogDrainCustomEnabled', 'isLogDrainCloudwatchEnabled'];

    /** The listbox of a provider is disabled while another provider is enabled. */
    const otherEnabled = (field: EnabledField): boolean => enabledFields.some((other) => other !== field && form[other]);
</script>

{#snippet status(field: EnabledField)}
    <Listbox id={field} label="Status" options={statusOptions} disabled={otherEnabled(field) || !canUpdate}
        bind:value={() => String(form[field]), (value) => (form[field] = value === 'true')}
        onchange={() => post(urls.instant)} error={errors[field]} />
{/snippet}

<ServerLayout {serverLayout} activeMenu="log-drains">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if isFunctional}
            <SettingsSection id="server-log-drains-overview-section" title="Log drains"
                helper="Forward container logs from this server to one external destination.">
                {#snippet actions()}
                    <StatusBadge status={drainActive ? 'Active' : 'Not configured'} type={drainActive ? 'success' : 'neutral'} />
                {/snippet}
                <p class="text-sm leading-6 text-neutral-600 dark:text-fg-dim">
                    Only one log drain can be active at a time. Disable the current destination before enabling
                    another provider.
                </p>
            </SettingsSection>

            <form onsubmit={(event) => { event.preventDefault(); post(urls.submit); }} class="contents">
                <UnsavedBar dirty={formDirty} {saving} onsave={() => post(urls.submit)} />

                <SettingsSection id="server-new-relic-drain-section" title="New Relic" helper="Send logs through the New Relic Log API.">
                    <div class="grid gap-4 lg:grid-cols-3">
                        {@render status('isLogDrainNewRelicEnabled')}
                        <Input type="password" id="logDrainNewRelicLicenseKey" label="License key" required={form.isLogDrainNewRelicEnabled}
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainNewRelicLicenseKey}
                            dirty={isDirty('logDrainNewRelicLicenseKey')} error={errors.logDrainNewRelicLicenseKey} />
                        <Input id="logDrainNewRelicBaseUri" label="Endpoint" required={form.isLogDrainNewRelicEnabled}
                            placeholder="https://log-api.eu.newrelic.com/log/v1" helper="Use the EU or US New Relic Log API endpoint."
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainNewRelicBaseUri}
                            dirty={isDirty('logDrainNewRelicBaseUri')} error={errors.logDrainNewRelicBaseUri} />
                    </div>
                </SettingsSection>
                <SettingsSection id="server-axiom-drain-section" title="Axiom" helper="Send logs to an Axiom dataset using its ingest API.">
                    <div class="mb-4 max-w-sm">
                        {@render status('isLogDrainAxiomEnabled')}
                    </div>
                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input type="password" id="logDrainAxiomApiKey" label="API key" required={form.isLogDrainAxiomEnabled}
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainAxiomApiKey}
                            dirty={isDirty('logDrainAxiomApiKey')} error={errors.logDrainAxiomApiKey} />
                        <Input id="logDrainAxiomDatasetName" label="Dataset name" required={form.isLogDrainAxiomEnabled}
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainAxiomDatasetName}
                            dirty={isDirty('logDrainAxiomDatasetName')} error={errors.logDrainAxiomDatasetName} />
                        <Input id="logDrainAxiomDomain" label="Edge domain" required={form.isLogDrainAxiomEnabled}
                            placeholder="us-east-1.aws.edge.axiom.co"
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainAxiomDomain}
                            dirty={isDirty('logDrainAxiomDomain')} error={errors.logDrainAxiomDomain}>
                            {#snippet helper()}
                                Base domain of the edge deployment of your Axiom organization.<br><br>US: <code>us-east-1.aws.edge.axiom.co</code><br>EU: <code>eu-central-1.aws.edge.axiom.co</code>
                            {/snippet}
                        </Input>
                    </div>
                </SettingsSection>
                <SettingsSection id="server-cloudwatch-drain-section" title="Amazon CloudWatch Logs">
                    {#snippet helper()}
                        Send container logs directly to CloudWatch Logs using the Docker awslogs logging driver.<br><br>AWS credentials are read by the Docker daemon on this server, not by Coolify. Attach an IAM instance role, or configure <code>AWS_ACCESS_KEY_ID</code> and <code>AWS_SECRET_ACCESS_KEY</code> for the Docker service or in <code>/root/.aws/credentials</code>.<br><br>The credentials need <code>logs:CreateLogStream</code> and <code>logs:PutLogEvents</code>, plus <code>logs:CreateLogGroup</code> if the log group does not exist yet.<br><br>Delivery errors do not stop containers; they appear in the Docker daemon logs (<code>journalctl -u docker</code>). Redeploy or restart resources to apply the logging driver.
                    {/snippet}
                    <div class="mb-4 max-w-sm">
                        {@render status('isLogDrainCloudwatchEnabled')}
                    </div>
                    <div class="grid gap-4 lg:grid-cols-3">
                        <Input id="logDrainCloudwatchGroup" label="Log group" placeholder="/coolify/production" required={form.isLogDrainCloudwatchEnabled}
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainCloudwatchGroup}
                            dirty={isDirty('logDrainCloudwatchGroup')} error={errors.logDrainCloudwatchGroup} />
                        <Input id="logDrainCloudwatchStreamPrefix" label="Log stream prefix" placeholder="docker/"
                            helper="Optional. Log streams are named after the container, prefixed with this value (e.g. docker/&lt;container name&gt;)."
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainCloudwatchStreamPrefix}
                            dirty={isDirty('logDrainCloudwatchStreamPrefix')} error={errors.logDrainCloudwatchStreamPrefix} />
                        <Input id="logDrainCloudwatchRegion" label="Region" placeholder="us-east-1" required={form.isLogDrainCloudwatchEnabled}
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainCloudwatchRegion}
                            dirty={isDirty('logDrainCloudwatchRegion')} error={errors.logDrainCloudwatchRegion} />
                    </div>
                </SettingsSection>
                <SettingsSection id="server-custom-drain-section" title="Custom Fluent Bit"
                    helper="Provide the full Fluent Bit configuration and an optional parser configuration. The configuration must have an [INPUT] section with Name forward: containers send their logs to this input on port 24224. To use credential or certificate files, copy them to /data/coolify/log-drains/files on the server. Fluent Bit reads them at /files, for example: google_service_credentials /files/gcp.json">
                    <div class="mb-4 max-w-sm">
                        {@render status('isLogDrainCustomEnabled')}
                    </div>
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Textarea rows={8} id="logDrainCustomConfig" label="Fluent Bit configuration" required={form.isLogDrainCustomEnabled}
                            placeholder={['[INPUT]', '    Name forward', '', '[OUTPUT]', '    Name  stdout', '    Match *'].join('\n')}
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainCustomConfig}
                            dirty={isDirty('logDrainCustomConfig')} error={errors.logDrainCustomConfig} />
                        <Textarea rows={8} id="logDrainCustomConfigParser" label="Parser configuration"
                            disabled={drainActive || !canUpdate} bind:value={form.logDrainCustomConfigParser}
                            dirty={isDirty('logDrainCustomConfigParser')} error={errors.logDrainCustomConfigParser} />
                    </div>
                </SettingsSection>
            </form>
        {:else}
            <SettingsSection title="Log drains" helper="Forward container logs from this server to an external destination.">
                <Empty size="sm" title="Server validation required" description="Validate this server before configuring log drains."
                    iconName="notifications" />
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
