<script lang="ts" module>
    /** UpdateTrafficAnalyticsSettings::values() (the Livewire properties of Livewire\Server\TrafficAnalyticsSettings). */
    export type TrafficSettingsForm = {
        trafficTopn: number | string | null;
        trafficSampleThreshold: number | string | null;
        trafficRetention1hDays: number | string | null;
        trafficRetention1dDays: number | string | null;
        isGeoipEnabled: boolean;
        geoipRefreshDays: number | string | null;
        geoipMaxmindLicenseKey: string | null;
        trafficIpMode: string;
    };
    export type TrafficSettings = {
        enabled: boolean;
        unsupportedReason: string | null;
        caddyRedeployNote: string | null;
        outdatedCaddyImage: string | null;
        recommendedCaddyImage: string;
        form: TrafficSettingsForm;
        urls: { save: string; toggle: string };
    };
</script>

<script lang="ts">
    // livewire/server/analytics/show.blade.php (Livewire\Server\Analytics\Show): the traffic analytics settings
    // (livewire/server/traffic-analytics-settings.blade.php, only for users who may update the server) and the traffic
    // of this server (components/analytics/TrafficAnalytics.svelte with scopedServerUuid). The settings post to the
    // server, which answers with the page; the traffic is a deferred prop while the server collects it (lazy).
    import { Deferred, router } from '@inertiajs/svelte';
    import AnalyticsPlaceholder from '@/components/analytics/AnalyticsPlaceholder.svelte';
    import TrafficAnalytics from '@/components/analytics/TrafficAnalytics.svelte';
    import type { AnalyticsState } from '@/components/analytics/types';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { onPropReload } from '@/lib/propReload';

    let { serverLayout, settings, trafficEnabled, dataUrl, analytics }: {
        serverLayout: ServerLayoutData;
        settings: TrafficSettings | null;
        trafficEnabled: boolean;
        dataUrl: string;
        analytics?: AnalyticsState;
    } = $props();

    const emptyForm: TrafficSettingsForm = {
        trafficTopn: null, trafficSampleThreshold: null, trafficRetention1hDays: null, trafficRetention1dDays: null,
        isGeoipEnabled: false, geoipRefreshDays: null, geoipMaxmindLicenseKey: null, trafficIpMode: 'full',
    };
    // svelte-ignore state_referenced_locally
    let form = $state<TrafficSettingsForm>({ ...(settings?.form ?? emptyForm) });
    // The values the server last saw (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<TrafficSettingsForm>({ ...(settings?.form ?? emptyForm) });
    let saving = $state(false);

    onPropReload('settings', () => {
        if (settings) {
            form = { ...settings.form };
            snapshot = { ...settings.form };
        }
    });

    const isDirty = (field: keyof TrafficSettingsForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof TrafficSettingsForm)[]).some(isDirty));

    function save(): Promise<void> {
        if (!settings) {
            return Promise.resolve();
        }
        const sent = { ...form };
        snapshot = sent;
        saving = true;
        return new Promise((resolve) => {
            router.post(settings.urls.save, sent, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => {
                    saving = false;
                    resolve();
                },
            });
        });
    }

    function toggle(): Promise<true> {
        return new Promise((resolve) => {
            router.post(settings?.urls.toggle ?? '', {}, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => resolve(true),
            });
        });
    }
</script>

<ServerLayout {serverLayout} activeMenu="analytics">
    <div class="flex w-full min-w-0 flex-col gap-6">
        {#if settings}
            <div class="application-settings-form flex w-full flex-col gap-6">
                <form onsubmit={(event) => { event.preventDefault(); save(); }} class="contents">
                    {#if settings.enabled}
                        <UnsavedBar dirty={formDirty} {saving} onsave={save} />
                    {/if}

                    <SettingsSection id="server-traffic-analytics-settings-section" title="Traffic analytics"
                        helper="Control proxy traffic collection, retention, and visitor geolocation for this server.">
                        {#snippet actions()}
                            {#if settings.enabled}
                                <div class="flex items-center gap-3">
                                    <ModalConfirmation title="Disable traffic analytics?" buttonTitle="Disable traffic analytics"
                                        actions={['Disabling traffic analytics will restart Sentinel and the proxy. Your applications will experience a brief interruption.']}
                                        warningMessage="Application traffic may be interrupted while Sentinel and the proxy restart."
                                        confirmWithText={false} confirmWithPassword={false} step2ButtonText="Disable traffic analytics"
                                        onsubmit={toggle} />
                                </div>
                            {/if}
                        {/snippet}

                        {#if settings.outdatedCaddyImage}
                            <!-- components/server/caddy-image-outdated-callout.blade.php -->
                            <Callout type="warning" title="Caddy proxy image is outdated">
                                The proxy configuration uses <span class="font-mono">{settings.outdatedCaddyImage}</span>. Per-resource traffic analytics and
                                current Caddy features need version 2.9 or newer. To fix this, change the image in the proxy configuration to
                                <span class="font-mono">{settings.recommendedCaddyImage}</span>, then restart the proxy.
                            </Callout>
                        {/if}

                        {#if settings.enabled}
                            {#if settings.caddyRedeployNote}
                                <Callout type="info" title="Redeploy to start logging">{settings.caddyRedeployNote}</Callout>
                            {/if}
                            <div class="grid gap-4 lg:grid-cols-2">
                                <Input type="number" min="1" id="trafficTopn" label="Top-N cap" required
                                    helper="Maximum distinct values kept per dimension (paths, countries, browsers). Overflow folds into Other."
                                    bind:value={form.trafficTopn} dirty={isDirty('trafficTopn')} />
                                <Input type="number" min="0" id="trafficSampleThreshold" label="Sample threshold" required
                                    helper="Events per second above which Sentinel starts sampling. 0 disables sampling."
                                    bind:value={form.trafficSampleThreshold} dirty={isDirty('trafficSampleThreshold')} />
                                <Input type="number" min="1" id="trafficRetention1hDays" label="Hourly retention" required
                                    helper="Days of hourly rollups to keep. This is the fine-grained history window."
                                    bind:value={form.trafficRetention1hDays} dirty={isDirty('trafficRetention1hDays')} />
                                <Input type="number" min="1" id="trafficRetention1dDays" label="Daily retention" required
                                    helper="Days of daily rollups to keep before deletion."
                                    bind:value={form.trafficRetention1dDays} dirty={isDirty('trafficRetention1dDays')} />
                                <Listbox id="isGeoipEnabled" label="Geolocation"
                                    value={form.isGeoipEnabled ? 'true' : 'false'}
                                    onchange={(value) => { form.isGeoipEnabled = value === 'true'; }}
                                    options={[
                                        { value: 'true', label: 'Enabled' },
                                        { value: 'false', label: 'Disabled' },
                                    ]}
                                    helper="Country enrichment from visitor IPs. Disable to skip GeoIP lookups." />
                                <Listbox id="trafficIpMode" label="Client IP addresses" bind:value={form.trafficIpMode}
                                    options={[
                                        { value: 'full', label: 'Full' },
                                        { value: 'anonymized', label: 'Anonymized (/24 IPv4, /48 IPv6)' },
                                        { value: 'off', label: 'Disabled' },
                                    ]}
                                    helper="How Sentinel stores visitor IPs for the Top IPs list. Anonymized keeps only the network. Disabled does not store IPs or visitor cities. When you change this setting, Sentinel deletes the stored IPs that the new setting does not allow." />
                                <Input type="number" min="1" id="geoipRefreshDays" label="GeoIP refresh interval" required
                                    helper="Days between GeoIP database update checks."
                                    bind:value={form.geoipRefreshDays} dirty={isDirty('geoipRefreshDays')} />
                                <Input type="password" id="geoipMaxmindLicenseKey" label="MaxMind GeoIP license key" placeholder="Optional"
                                    helper="Used to download the GeoLite2 database for visitor geolocation. Leave empty to use the default database source."
                                    bind:value={form.geoipMaxmindLicenseKey} dirty={isDirty('geoipMaxmindLicenseKey')} />
                            </div>
                        {:else}
                            <Empty size="sm" title="Traffic analytics is disabled"
                                description={settings.unsupportedReason ?? 'Enable traffic analytics to collect proxy access logs and geolocate visitor traffic.'}
                                iconName="dashboard">
                                <div class="flex items-center gap-3">
                                    {#if settings.unsupportedReason}
                                        <Button disabled tooltip={settings.unsupportedReason}>
                                            Enable traffic analytics
                                        </Button>
                                    {:else}
                                        <ModalConfirmation title="Enable traffic analytics?" buttonTitle="Enable traffic analytics"
                                            actions={['Enabling traffic analytics will restart Sentinel and the proxy. Your applications will experience a brief interruption.']}
                                            warningMessage="Application traffic may be interrupted while Sentinel and the proxy restart."
                                            confirmWithText={false} confirmWithPassword={false} step2ButtonText="Enable traffic analytics"
                                            isHighlightedButton onsubmit={toggle} />
                                    {/if}
                                </div>
                            </Empty>
                        {/if}
                    </SettingsSection>
                </form>
            </div>
        {/if}

        {#key trafficEnabled}
            <Deferred data="analytics">
                {#snippet fallback()}
                    <AnalyticsPlaceholder scoped />
                {/snippet}
                {#if analytics}
                    <TrafficAnalytics state={analytics} {dataUrl} scopedServerUuid={serverLayout.uuid} />
                {/if}
            </Deferred>
        {/key}
    </div>
</ServerLayout>
