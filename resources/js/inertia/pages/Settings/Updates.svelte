<script lang="ts">
    // livewire/settings/updates.blade.php: the update channel, the check and update frequencies, the registry,
    // automatic updates, and the large upgrade button. Web\Settings\UpdatesController saves (submit), saves at
    // once for the "Automatic updates" listbox (instantSave), and checks for updates (checkManually).
    import { router, useForm } from '@inertiajs/svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';
    import UpgradeButton from '@/components/shell/Upgrade/UpgradeButton.svelte';
    import type { UpgradeState } from '@/components/shell/Upgrade/upgradeFlow.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import CopyInput from '@/components/ui/CopyInput.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    type Settings = {
        auto_update_frequency: string;
        update_check_frequency: string;
        is_auto_update_enabled: boolean;
        docker_registry_url: string;
        update_channel: string;
        update_custom_tag: string | null;
    };

    type Postgres = {
        version: string;
        supportedUntil: string | null;
        isSupportEnding: boolean;
        upgrade: { major: number; command: string } | null;
    };

    let { settings, autoUpdateLocked, fullUpgrade, postgres, urls, fieldValues, errors = {} }: {
        settings: Settings;
        autoUpdateLocked: boolean;
        fullUpgrade: UpgradeState;
        postgres: Postgres | null;
        urls: { save: string; instantSave: string; check: string };
        fieldValues: Partial<Pick<Settings, 'auto_update_frequency' | 'update_check_frequency'>>;
        errors?: Record<string, string>;
    } = $props();

    // svelte-ignore state_referenced_locally (the values of mount())
    const form = useForm({ ...settings, update_custom_tag: settings.update_custom_tag ?? '' });
    // The values that the server last received (wire:dirty).
    // svelte-ignore state_referenced_locally
    let synced = $state({ ...settings, update_custom_tag: settings.update_custom_tag ?? '' });
    let checking = $state(false);

    // A failed submit with an empty cron field gets the default value, like the Livewire component.
    $effect(() => {
        for (const [key, value] of Object.entries(fieldValues)) {
            form[key as 'auto_update_frequency' | 'update_check_frequency'] = value;
            synced[key as 'auto_update_frequency' | 'update_check_frequency'] = value;
        }
    });

    const dirtyFields = $derived({
        update_check_frequency: form.update_check_frequency !== synced.update_check_frequency,
        auto_update_frequency: form.auto_update_frequency !== synced.auto_update_frequency,
        update_channel: form.update_channel !== synced.update_channel,
        update_custom_tag: form.update_custom_tag !== synced.update_custom_tag,
        docker_registry_url: form.docker_registry_url !== synced.docker_registry_url,
    });
    // x-unsaved-bar targets: automatic updates (instant save) are not in them, so the bar does not flash.
    const isDirty = $derived(Object.values(dirtyFields).some(Boolean));

    function payload(): Settings {
        return { ...form.data(), update_custom_tag: form.update_custom_tag || null };
    }

    // Every Livewire request sends the deferred fields, so afterwards nothing is dirty, also after a failed save.
    function post(url: string): Promise<void> {
        const sent = { ...form.data() };

        return new Promise((resolve) => {
            form.transform(() => payload()).post(url, {
                preserveScroll: true,
                preserveState: true,
                only: ['settings', 'fullUpgrade', 'upgrade', 'fieldValues', 'errors'],
                onFinish: () => {
                    synced = sent;
                    resolve();
                },
            });
        });
    }

    function submit(event?: SubmitEvent): void {
        event?.preventDefault();
        post(urls.save);
    }

    function instantSave(value: ListboxValue): Promise<void> {
        form.is_auto_update_enabled = value === 'true';

        return post(urls.instantSave);
    }

    function checkManually(): void {
        checking = true;
        router.post(urls.check, {}, {
            preserveScroll: true,
            preserveState: true,
            only: ['fullUpgrade', 'upgrade'],
            onFinish: () => (checking = false),
        });
    }

    // Field errors of the page response (a failed save renders the page with `errors`).
    const fieldError = (key: string): string | undefined => form.errors[key as keyof Settings] ?? errors[key];

    const channelOptions = [
        { value: 'stable', label: 'Stable', description: 'Stable releases' },
        { value: 'preview', label: 'Preview', description: 'Betas and release candidates, then the stable release' },
        { value: 'nightly', label: 'Nightly', description: 'Early access to the next version, two builds each day. Less tested' },
        { value: 'custom', label: 'Custom image', description: 'A pinned image, such as the build of a pull request' },
    ];
    const registryOptions = [
        { value: 'docker.io', label: 'Docker Hub' },
        { value: 'ghcr.io', label: 'GitHub Container Registry' },
    ];
    const enabledOptions = [
        { value: 'true', label: 'Enabled' },
        { value: 'false', label: 'Disabled' },
    ];
</script>

<SettingsLayout>
    <form onsubmit={submit} class="application-settings-form flex min-w-0 flex-col gap-6">
        <!-- Excludes is_auto_update_enabled (instantSave) so the bar does not flash. -->
        <UnsavedBar dirty={isDirty} saving={form.processing} onsave={() => submit()} />

        <SettingsSection title="Updates" helper="Install the latest Coolify version manually when an update is available.">
            {#snippet actions()}
                {#if fullUpgrade}
                    <UpgradeButton upgrade={fullUpgrade} fullButton />
                {/if}
                <Button onclick={checkManually} loading={checking}>
                    <Reicon name="refresh" class="size-3.5" />
                    Check now
                </Button>
            {/snippet}
            <div class="grid gap-4 lg:grid-cols-2">
                <Listbox id="update_channel" label="Channel" options={channelOptions} bind:value={form.update_channel}
                    error={fieldError('update_channel')} helper="The versions this instance upgrades to." />

                {#if form.update_channel === 'custom'}
                    <div>
                        <Input required id="update_custom_tag" label="Image tag" placeholder="pr-1234"
                            bind:value={form.update_custom_tag} dirty={dirtyFields.update_custom_tag}
                            error={fieldError('update_custom_tag')}
                            helper="A tag of ghcr.io/coollabsio/coolify, such as pr-1234 for the build of pull request 1234." />
                    </div>
                {:else}
                    <div class="hidden lg:block"></div>
                {/if}

                {#if form.update_channel === 'stable'}
                    <div class="lg:col-span-2">
                        <Callout type="info" title="Try the next version early">
                            The Nightly channel installs a build of the next version two times each day.
                            Nightly builds get less testing and can break this instance.
                        </Callout>
                    </div>
                {:else if form.update_channel === 'nightly'}
                    <div class="lg:col-span-2">
                        <Callout type="danger" title="Nightly builds can break this instance">
                            Nightly builds are untested builds of the next version. Things can break at any time and
                            breaking changes are possible, including database changes a stable release does not expect.
                            Back up first and use nightly only on an instance you can rebuild. After switching back to stable,
                            the instance keeps getting the nightlies of its version until that version is released as stable.
                        </Callout>
                    </div>
                {:else if form.update_channel === 'custom'}
                    <div class="lg:col-span-2">
                        <Callout type="danger" title="A custom image can break this instance">
                            The image installs only when you upgrade to it here, and automatic updates pause until you
                            switch back to a channel. Pull request builds are untested and can include database changes
                            a later release does not expect.
                        </Callout>
                    </div>
                {/if}

                <Input required id="update_check_frequency" label="Check frequency" placeholder="0 * * * *"
                    bind:value={form.update_check_frequency} dirty={dirtyFields.update_check_frequency}
                    error={fieldError('update_check_frequency')}
                    helper="A cron expression or preset such as hourly, daily, weekly, monthly, or yearly." />

                <Listbox id="docker_registry_url" label="Docker registry" options={registryOptions}
                    bind:value={form.docker_registry_url} error={fieldError('docker_registry_url')}
                    helper="Switch registries if the current source is rate limited." />

                {#if autoUpdateLocked}
                    <Listbox disabled id="is_auto_update_enabled" label="Automatic updates"
                        helper="Controlled by the AUTOUPDATE environment variable." options={enabledOptions}
                        value={String(form.is_auto_update_enabled)} />
                {:else}
                    <Listbox id="is_auto_update_enabled" label="Automatic updates" options={enabledOptions}
                        value={String(form.is_auto_update_enabled)} onchange={instantSave} />
                {/if}

                {#if !autoUpdateLocked && form.is_auto_update_enabled}
                    <Input required id="auto_update_frequency" label="Update frequency" placeholder="0 0 * * *"
                        bind:value={form.auto_update_frequency} dirty={dirtyFields.auto_update_frequency}
                        error={fieldError('auto_update_frequency')}
                        helper="Cron expression or preset for installing updates." />
                {:else}
                    <Input label="Update frequency" disabled placeholder="Disabled" />
                {/if}
            </div>
        </SettingsSection>

        {#if postgres}
            <SettingsSection title="Instance database"
                helper="The PostgreSQL database that stores the data of this Coolify instance.">
                <div class="flex flex-col gap-4">
                    <div class="grid gap-4 lg:grid-cols-2">
                        <Input label="PostgreSQL version" readonly value={postgres.version} />
                        {#if postgres.supportedUntil}
                            <Input label="Supported until" readonly value={postgres.supportedUntil} />
                        {/if}
                    </div>
                    {#if postgres.upgrade}
                        <Callout type={postgres.isSupportEnding ? 'warning' : 'info'}
                            title={`PostgreSQL ${postgres.upgrade.major} is available`}>
                            {#if postgres.isSupportEnding}
                                Your version gets no security fixes after {postgres.supportedUntil}.
                            {:else}
                                The upgrade is optional.
                            {/if}
                            The upgrade runs in the terminal of the Coolify server. The dashboard is
                            unavailable during the upgrade, but your applications keep running. Let active deployments
                            finish first and read the
                            <a href="https://coolify.io/docs/core/instance-management/update-coolify-database"
                                class="font-medium underline" target="_blank" rel="noopener noreferrer">upgrade guide</a>.
                        </Callout>
                        <CopyInput label="Run as root on the Coolify server" text={postgres.upgrade.command} />
                    {/if}
                </div>
            </SettingsSection>
        {/if}
    </form>
</SettingsLayout>
