<script lang="ts" module>
    /** The fields of UpdateServerAdvancedSettings::RULES (the Livewire properties of Livewire\Server\Advanced). */
    export type ServerAdvancedForm = {
        serverDiskUsageCheckFrequency: string | null;
        serverDiskUsageNotificationThreshold: number | string | null;
        serverDiskUsageNotificationIntervalHours: number | string | null;
        concurrentBuilds: number | string | null;
        dynamicTimeout: number | string | null;
        deploymentQueueLimit: number | string | null;
        backupCompressionCpuPercentage: number | string | null;
    };
</script>

<script lang="ts">
    // livewire/server/advanced.blade.php (Livewire\Server\Advanced). Save posts the whole form (submit()); the
    // backup compression listbox posts it at once (instantSave()). The server answers with the page, whose `form`
    // prop is the form after the request, like the Livewire properties.
    import { router } from '@inertiajs/svelte';
    import { untrack } from 'svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxOption } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';

    let { serverLayout, canUpdate, form: serverForm, url, errors = {} }: {
        serverLayout: ServerLayoutData;
        canUpdate: boolean;
        form: ServerAdvancedForm;
        url: string;
        errors?: Partial<Record<keyof ServerAdvancedForm, string>>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let form = $state<ServerAdvancedForm>({ ...serverForm });
    // The form as the server last saw it (the Livewire snapshot that wire:dirty compares with).
    // svelte-ignore state_referenced_locally
    let snapshot = $state<ServerAdvancedForm>({ ...serverForm });
    let saving = $state(false);

    $effect.pre(() => {
        const next = serverForm;
        untrack(() => {
            form = { ...next };
            snapshot = { ...next };
        });
    });

    const isDirty = (field: keyof ServerAdvancedForm): boolean => String(form[field] ?? '') !== String(snapshot[field] ?? '');
    const formDirty = $derived((Object.keys(form) as (keyof ServerAdvancedForm)[]).some(isDirty));

    function post(): Promise<void> {
        const sent = { ...form };
        snapshot = sent;
        saving = true;

        return new Promise((resolve) => {
            router.post(url, sent, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => {
                    saving = false;
                    resolve();
                },
            });
        });
    }

    const compressionOptions: ListboxOption[] = [
        { value: 25, label: 'Low (25%)' },
        { value: 50, label: 'Balanced (50%)' },
        { value: 75, label: 'High (75%)' },
        { value: 100, label: 'Maximum (100%)' },
    ];
</script>

<ServerLayout {serverLayout} activeMenu="advanced">
    <form onsubmit={(event) => { event.preventDefault(); post(); }} class="application-settings-form flex w-full flex-col gap-6">
        <UnsavedBar dirty={formDirty} {saving} onsave={post} />

        <SettingsSection id="server-disk-usage-section" title="Disk usage"
            helper="Control when Coolify checks this server and when your team is notified.">
            <div class="grid gap-4 lg:grid-cols-3">
                <Input id="serverDiskUsageCheckFrequency" label="Check frequency" placeholder="0 23 * * *" required disabled={!canUpdate}
                    helper="Cron expression or preset such as hourly, daily, weekly, monthly, or yearly."
                    bind:value={form.serverDiskUsageCheckFrequency} dirty={isDirty('serverDiskUsageCheckFrequency')} error={errors.serverDiskUsageCheckFrequency} />
                <Input id="serverDiskUsageNotificationThreshold" type="number" min="1" max="99" label="Notification threshold" required disabled={!canUpdate}
                    helper="Notify the team when root filesystem usage exceeds this percentage."
                    bind:value={form.serverDiskUsageNotificationThreshold} dirty={isDirty('serverDiskUsageNotificationThreshold')} error={errors.serverDiskUsageNotificationThreshold} />
                <Input id="serverDiskUsageNotificationIntervalHours" type="number" min="1" max="720" label="Notification interval (hours)" required disabled={!canUpdate}
                    helper="Minimum time between high disk usage notifications for this server."
                    bind:value={form.serverDiskUsageNotificationIntervalHours} dirty={isDirty('serverDiskUsageNotificationIntervalHours')} error={errors.serverDiskUsageNotificationIntervalHours} />
            </div>
        </SettingsSection>

        <SettingsSection id="server-backups-section" title="Backups"
            helper="Limit how much CPU volume backup compression may use on this server.">
            <Listbox id="backupCompressionCpuPercentage" label="Backup compression CPU" disabled={!canUpdate}
                helper="Sets how many CPU threads can be used to compress volume backups, based on this server's available CPUs."
                options={compressionOptions} bind:value={form.backupCompressionCpuPercentage} onchange={post}
                error={errors.backupCompressionCpuPercentage} />
        </SettingsSection>

        <SettingsSection id="server-builds-section" title="Builds"
            helper="Set deployment concurrency, execution timeouts, and queue capacity.">
            <div class="grid gap-4 lg:grid-cols-3">
                <Input id="concurrentBuilds" type="number" min="1" label="Concurrent builds" required disabled={!canUpdate}
                    helper="Maximum deployments that can build at the same time."
                    bind:value={form.concurrentBuilds} dirty={isDirty('concurrentBuilds')} error={errors.concurrentBuilds} />
                <Input id="dynamicTimeout" type="number" min="1" label="Deployment timeout" required disabled={!canUpdate}
                    helper="Maximum deployment duration in seconds."
                    bind:value={form.dynamicTimeout} dirty={isDirty('dynamicTimeout')} error={errors.dynamicTimeout} />
                <Input id="deploymentQueueLimit" type="number" min="1" label="Queue limit" required disabled={!canUpdate}
                    helper="Maximum queued deployments before new requests are rejected."
                    bind:value={form.deploymentQueueLimit} dirty={isDirty('deploymentQueueLimit')} error={errors.deploymentQueueLimit} />
            </div>
        </SettingsSection>
    </form>
</ServerLayout>
