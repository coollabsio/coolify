<script lang="ts" module>
    /** The Livewire properties of Livewire\Server\LogDrains that the form posts. */
    export type LogDrainsForm = {
        selectedLogDrainType: string;
        /** type => field => value (SaveServerLogDrains::config()). */
        logDrainConfig: Record<string, Record<string, string | null>>;
    };
</script>

<script lang="ts">
    // livewire/server/log-drains.blade.php (Livewire\Server\LogDrains). Save posts the fields of every destination
    // (submit()); "Enable" and "Disable" post them with the destination (toggleLogDrain(), which starts or stops the
    // log drain service). The server answers with the page, whose `form` prop is the form after the request.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { serverLayout, isFunctional, canUpdate, drainActive, logDrainTypes, logDrainType, form: serverForm, urls, errors = {} }: {
        serverLayout: ServerLayoutData;
        isFunctional: boolean;
        canUpdate: boolean;
        /** Server::isLogDrainEnabled() (saved state). */
        drainActive: boolean;
        /** LogDrainType::options(). */
        logDrainTypes: ListboxOption[];
        /** The active destination, or null when no log drain is enabled: its fields are read-only. */
        logDrainType: string | null;
        form: LogDrainsForm;
        urls: { submit: string; toggle: string };
        /** Keyed by the Livewire property path, for example logDrainConfig.newrelic.license_key. */
        errors?: Record<string, string>;
    } = $props();

    const copy = (value: LogDrainsForm): LogDrainsForm => ({
        selectedLogDrainType: value.selectedLogDrainType,
        logDrainConfig: Object.fromEntries(Object.entries(value.logDrainConfig).map(([type, fields]) => [type, { ...fields }])),
    });

    // svelte-ignore state_referenced_locally
    let form = $state<LogDrainsForm>(copy(serverForm));
    // svelte-ignore state_referenced_locally
    let snapshot = $state<LogDrainsForm>(copy(serverForm));
    let saving = $state(false);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = copy(next);
            snapshot = copy(next);
        });
    });

    const isDirty = (type: string, key: string): boolean =>
        String(form.logDrainConfig[type]?.[key] ?? '') !== String(snapshot.logDrainConfig[type]?.[key] ?? '');
    const formDirty = $derived(Object.entries(form.logDrainConfig).some(([type, fields]) => Object.keys(fields).some((key) => isDirty(type, key))));

    const isActive = $derived(logDrainType !== null);
    const selected = $derived(form.selectedLogDrainType);
    const selectedLabel = $derived(logDrainTypes.find((option) => option.value === selected)?.label ?? '');

    function post(url: string, extra: Record<string, string> = {}): void {
        const sent = copy(form);
        snapshot = copy(sent);
        saving = true;
        router.post(url, { ...sent, ...extra }, {
            preserveScroll: true,
            preserveState: true,
            onFinish: () => (saving = false),
        });
    }

    /** The props of the field `key` of the destination `type`. */
    function field(type: string, key: string) {
        return {
            id: `logDrainConfig.${type}.${key}`,
            disabled: isActive || !canUpdate,
            dirty: isDirty(type, key),
            error: errors[`logDrainConfig.${type}.${key}`],
        };
    }
</script>

<ServerLayout {serverLayout} activeMenu="log-drains">
    <div class="application-settings-form flex w-full flex-col gap-6">
        {#if isFunctional}
            <SettingsSection id="server-log-drains-overview-section" title="Log drains"
                helper="Forward container logs from this server to one external destination.">
                {#snippet actions()}
                    <StatusBadge status={drainActive ? 'Active' : 'Not configured'} type={drainActive ? 'success' : 'neutral'} />
                {/snippet}
                <p class="text-sm leading-6 text-neutral-600 dark:text-fg-dim">
                    Only one log drain can be active at a time. Disable the current destination before you select
                    another one.
                </p>
            </SettingsSection>

            <form onsubmit={(event) => { event.preventDefault(); post(urls.submit); }} class="contents">
                <UnsavedBar dirty={formDirty} {saving} onsave={() => post(urls.submit)} />

                <SettingsSection id="server-log-drain-destination-section" title="Destination"
                    helper="Select where this server sends container logs. Settings are kept for each destination.">
                    <div class="flex flex-col gap-4 sm:flex-row sm:items-end">
                        <div class="w-full max-w-sm">
                            <Listbox id="selectedLogDrainType" label="Destination" options={logDrainTypes}
                                disabled={isActive || !canUpdate} bind:value={form.selectedLogDrainType} />
                        </div>
                        {#if canUpdate}
                            {#if isActive && logDrainType}
                                <Button disabled={saving} onclick={() => post(urls.toggle, { type: logDrainType })}>
                                    Disable {selectedLabel}
                                </Button>
                            {:else}
                                <Button isHighlighted disabled={saving} onclick={() => post(urls.toggle, { type: selected })}>
                                    Enable {selectedLabel}
                                </Button>
                            {/if}
                        {/if}
                    </div>
                </SettingsSection>

                {#if selected === 'newrelic'}
                    <SettingsSection id="server-new-relic-drain-section" title="New Relic" helper="Send logs through the New Relic Log API.">
                        <div class="grid gap-4 lg:grid-cols-2">
                            <Input type="password" label="License key" {...field('newrelic', 'license_key')}
                                bind:value={form.logDrainConfig.newrelic.license_key} />
                            <Input label="Endpoint" placeholder="https://log-api.eu.newrelic.com/log/v1"
                                helper="Use the EU or US New Relic Log API endpoint." {...field('newrelic', 'base_uri')}
                                bind:value={form.logDrainConfig.newrelic.base_uri} />
                        </div>
                    </SettingsSection>
                {:else if selected === 'axiom'}
                    <SettingsSection id="server-axiom-drain-section" title="Axiom" helper="Send logs to an Axiom dataset using its ingest API.">
                        <div class="grid gap-4 lg:grid-cols-3">
                            <Input type="password" label="API key" {...field('axiom', 'api_key')}
                                bind:value={form.logDrainConfig.axiom.api_key} />
                            <Input label="Dataset name" {...field('axiom', 'dataset_name')}
                                bind:value={form.logDrainConfig.axiom.dataset_name} />
                            <Input label="Edge domain" placeholder="us-east-1.aws.edge.axiom.co" {...field('axiom', 'domain')}
                                bind:value={form.logDrainConfig.axiom.domain}>
                                {#snippet helper()}
                                    Base domain of the edge deployment of your Axiom organization.<br><br>US: <code>us-east-1.aws.edge.axiom.co</code><br>EU: <code>eu-central-1.aws.edge.axiom.co</code>
                                {/snippet}
                            </Input>
                        </div>
                    </SettingsSection>
                {:else if selected === 'cloudwatch'}
                    <SettingsSection id="server-cloudwatch-drain-section" title="Amazon CloudWatch Logs">
                        {#snippet helper()}
                            Send container logs directly to CloudWatch Logs using the Docker awslogs logging driver.<br><br>AWS credentials are read by the Docker daemon on this server, not by Coolify. Attach an IAM instance role, or configure <code>AWS_ACCESS_KEY_ID</code> and <code>AWS_SECRET_ACCESS_KEY</code> for the Docker service or in <code>/root/.aws/credentials</code>.<br><br>The credentials need <code>logs:CreateLogStream</code> and <code>logs:PutLogEvents</code>, plus <code>logs:CreateLogGroup</code> if the log group does not exist yet.<br><br>Delivery errors do not stop containers; they appear in the Docker daemon logs (<code>journalctl -u docker</code>). Redeploy or restart resources to apply the logging driver.
                        {/snippet}
                        <div class="grid gap-4 lg:grid-cols-3">
                            <Input label="Log group" placeholder="/coolify/production" {...field('cloudwatch', 'group')}
                                bind:value={form.logDrainConfig.cloudwatch.group} />
                            <Input label="Log stream prefix" placeholder="docker/"
                                helper="Optional. Log streams are named after the container, prefixed with this value (e.g. docker/&lt;container name&gt;)."
                                {...field('cloudwatch', 'stream_prefix')} bind:value={form.logDrainConfig.cloudwatch.stream_prefix} />
                            <Input label="Region" placeholder="us-east-1" {...field('cloudwatch', 'region')}
                                bind:value={form.logDrainConfig.cloudwatch.region} />
                        </div>
                    </SettingsSection>
                {:else if selected === 'custom'}
                    <SettingsSection id="server-custom-drain-section" title="Custom Fluent Bit"
                        helper="Provide the full Fluent Bit configuration and an optional parser configuration. The configuration must have an [INPUT] section with Name forward: containers send their logs to this input on port 24224. To use credential or certificate files, copy them to /data/coolify/log-drains/files on the server. Fluent Bit reads them at /files, for example: google_service_credentials /files/gcp.json">
                        <div class="grid gap-4 lg:grid-cols-2">
                            <Textarea rows={8} label="Fluent Bit configuration"
                                placeholder={['[INPUT]', '    Name forward', '', '[OUTPUT]', '    Name  stdout', '    Match *'].join('\n')}
                                {...field('custom', 'config')} bind:value={form.logDrainConfig.custom.config} />
                            <Textarea rows={8} label="Parser configuration" {...field('custom', 'parser_config')}
                                bind:value={form.logDrainConfig.custom.parser_config} />
                        </div>
                    </SettingsSection>
                {/if}
            </form>
        {:else}
            <SettingsSection title="Log drains" helper="Forward container logs from this server to an external destination.">
                <Empty size="sm" title="Server validation required" description="Validate this server before configuring log drains."
                    iconName="notifications" />
            </SettingsSection>
        {/if}
    </div>
</ServerLayout>
