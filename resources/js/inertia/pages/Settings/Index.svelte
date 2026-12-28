<script lang="ts">
    // livewire/settings/index.blade.php: the General instance settings (App\Http\Controllers\Web\Settings\GeneralController).
    import { router } from '@inertiajs/svelte';
    import type { Page, RequestPayload } from '@inertiajs/core';
    import DomainConflictModal, { type DomainConflict } from '@/components/shared/DomainConflictModal.svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { formState } from '@/lib/formState.svelte';

    type Settings = {
        fqdn: string | null;
        is_dashboard_force_https_enabled: boolean;
        instance_name: string | null;
        public_ipv4: string | null;
        public_ipv6: string | null;
        instance_timezone: string;
        dev_helper_version: string | null;
    };

    let { settings, timezones, devHelper, devRuntime, domainConflicts, urls }: {
        settings: Settings;
        timezones: string[];
        devHelper: { defaultVersion: string } | null;
        devRuntime?: { database: string };
        domainConflicts: DomainConflict[];
        urls: { save: string; detectPublicIps: string };
    } = $props();

    // The form, and the values that the server has (the Livewire snapshot that wire:dirty compares with). Like
    // Livewire, every request takes over the form values, also a save that fails.
    const { form, snapshot, isDirty, isFormDirty, load, markSaved } = formState(() => settings);
    let busy = $state(false);
    let detecting = $state(false);
    let conflictModalOpen = $state(false);

    const showsHttpsRedirect = $derived((snapshot.fqdn ?? '').toLowerCase().startsWith('https://'));

    const timezoneOptions = $derived(timezones.map((timezone) => ({ value: timezone, label: timezone })));
    const ipHelper = 'Coolify detects this address on start only when the field is empty. Set it when the detected address is wrong. Detect looks it up again and saves it.';

    function toastType(page: Page): string | undefined {
        return ((page as Page & { flash?: { toast?: { type?: string } } }).flash?.toast?.type);
    }

    function post(url: string, data: RequestPayload, after: (page: Page) => void = () => {}): Promise<void> {
        busy = true;
        markSaved();
        return new Promise((resolve) => {
            router.post(url, data, {
                preserveScroll: true,
                preserveState: true,
                onSuccess: (page) => after(page),
                onFinish: () => {
                    busy = false;
                    resolve();
                },
            });
        });
    }

    // submit() of the Livewire component; force = confirmDomainUsage().
    function submit(force = false): Promise<void> {
        // submit() trims the URL before it validates.
        form.fqdn = typeof form.fqdn === 'string' ? form.fqdn.trim() : form.fqdn;
        return post(urls.save, { ...form, forceSaveDomains: force }, () => {
            conflictModalOpen = domainConflicts.length > 0;
        });
    }

    async function detectPublicIps(): Promise<void> {
        detecting = true;
        await post(urls.detectPublicIps, {}, (page) => {
            if (toastType(page) === 'success') {
                const saved = (page.props as unknown as { settings: Settings }).settings;
                load({ public_ipv4: saved.public_ipv4, public_ipv6: saved.public_ipv6 });
            }
        });
        detecting = false;
    }
</script>

<div>
    <SettingsLayout>
        <form onsubmit={(event) => { event.preventDefault(); submit(); }} class="application-settings-form flex w-full min-w-0 flex-col gap-6">
            <UnsavedBar dirty={isFormDirty(['fqdn', 'instance_name', 'public_ipv4', 'public_ipv6', 'dev_helper_version'])} saving={busy} onsave={() => submit()} />
            <SettingsSection title="General">
                {#snippet actions()}
                    {#if devRuntime}
                        <StatusBadge status="Go" type="neutral" />
                        <StatusBadge status={devRuntime.database} type="neutral" />
                    {/if}
                {/snippet}
                <div class="grid gap-4 lg:grid-cols-2">
                    <div class={[!showsHttpsRedirect && 'lg:col-span-2']}>
                        <Input id="fqdn" label="URL" bind:value={form.fqdn} dirty={isDirty('fqdn')} disabled={busy}
                            placeholder="https://coolify.yourdomain.com">
                            {#snippet helper()}
                                Enter the full URL of the instance (for example, https://dashboard.example.com).<br><br><span class="text-coollabs dark:text-brand-light">Important:</span> Include <b>https://</b> to secure the dashboard with HTTPS.<br><br>Passkeys are tied to this domain. If you change it, users must add their passkeys again.
                            {/snippet}
                        </Input>
                    </div>

                    {#if showsHttpsRedirect}
                        <div>
                            <Listbox id="is_dashboard_force_https_enabled" label="Redirect HTTP to HTTPS"
                                value={form.is_dashboard_force_https_enabled ? 'true' : 'false'}
                                onchange={(value) => { form.is_dashboard_force_https_enabled = value === 'true'; return submit(); }}
                                helper="Disable only when Cloudflare Tunnel or another proxy connects to Coolify over HTTP. Keep enabled when Cloudflare uses Full or Full (Strict) SSL."
                                options={[
                                    { value: 'true', label: 'Enabled' },
                                    { value: 'false', label: 'Disabled' },
                                ]} />
                        </div>
                    {/if}

                    <Input id="instance_name" label="Name" bind:value={form.instance_name} dirty={isDirty('instance_name')} disabled={busy}
                        placeholder="Coolify" helper="Custom name for this Coolify instance." />

                    <Listbox searchable id="instance_timezone" label="Instance timezone"
                        helper="Timezone used for update checks and the automatic update schedule."
                        searchPlaceholder="Search timezones" searchEmptyText="No matching timezone"
                        value={form.instance_timezone}
                        onchange={(value) => { form.instance_timezone = String(value); return submit(); }} options={timezoneOptions} />
                </div>
            </SettingsSection>

            <SettingsSection title="Network addresses">
                {#snippet actions()}
                    <Button onclick={detectPublicIps} loading={detecting} disabled={busy && !detecting}>
                        Detect
                    </Button>
                {/snippet}
                <div class="grid gap-4 lg:grid-cols-2">
                    <Input id="public_ipv4" type="password" label="Instance public IPv4" bind:value={form.public_ipv4}
                        dirty={isDirty('public_ipv4')} disabled={busy} helper={ipHelper} placeholder="1.2.3.4" autocomplete="new-password" />
                    <Input id="public_ipv6" type="password" label="Instance public IPv6" bind:value={form.public_ipv6}
                        dirty={isDirty('public_ipv6')} disabled={busy} helper={ipHelper} placeholder="2001:db8::1" autocomplete="new-password" />
                </div>
            </SettingsSection>

            {#if devHelper}
                <SettingsSection title="Development helper">
                    <Input id="dev_helper_version" label="Version override" bind:value={form.dev_helper_version}
                        dirty={isDirty('dev_helper_version')} disabled={busy}
                        helper="Override the default coolify-helper image version. Leave empty to use {devHelper.defaultVersion}."
                        placeholder={devHelper.defaultVersion} />
                </SettingsSection>
            {/if}
        </form>

        <DomainConflictModal conflicts={domainConflicts} bind:open={conflictModalOpen} onconfirm={() => submit(true)}>
            {#snippet consequences()}
                <ul class="mt-2 ml-4 list-disc">
                    <li>The Coolify instance domain will conflict with existing resources.</li>
                    <li>SSL certificates might not work correctly.</li>
                    <li>Routing behavior will be unpredictable.</li>
                    <li>You may not be able to access the Coolify dashboard properly.</li>
                </ul>
            {/snippet}
        </DomainConflictModal>
    </SettingsLayout>
</div>
