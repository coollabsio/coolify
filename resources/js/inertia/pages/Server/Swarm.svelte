<script lang="ts">
    // livewire/server/swarm.blade.php (Livewire\Server\Swarm). Each listbox posts both roles at once (instantSave());
    // the server answers with the page.
    import { router } from '@inertiajs/svelte';
    import ServerLayout from '@/components/server/ServerLayout.svelte';
    import type { ServerLayoutData } from '@/components/server/types';
    import Callout from '@/components/ui/Callout.svelte';
    import DeprecatedBadge from '@/components/ui/DeprecatedBadge.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { onPropReload } from '@/lib/propReload';

    type SwarmRoles = { isSwarmManager: boolean; isSwarmWorker: boolean };

    let { serverLayout, canUseSwarm, canUpdate, deprecation, saved, form: serverForm, url }: {
        serverLayout: ServerLayoutData;
        canUseSwarm: boolean;
        canUpdate: boolean;
        deprecation: string;
        saved: SwarmRoles;
        form: SwarmRoles;
        url: string;
    } = $props();

    const bool = (value: boolean): string => (value ? 'true' : 'false');
    // svelte-ignore state_referenced_locally
    let manager = $state(bool(serverForm.isSwarmManager));
    // svelte-ignore state_referenced_locally
    let worker = $state(bool(serverForm.isSwarmWorker));
    onPropReload('form', () => {
        manager = bool(serverForm.isSwarmManager);
        worker = bool(serverForm.isSwarmWorker);
    });

    function save(): Promise<void> {
        return new Promise((resolve) => {
            router.post(url, { isSwarmManager: manager === 'true', isSwarmWorker: worker === 'true' }, {
                preserveScroll: true,
                preserveState: true,
                onFinish: () => resolve(),
            });
        });
    }

    const onchange = (_value: ListboxValue): Promise<void> => save();
</script>

<ServerLayout {serverLayout} activeMenu="swarm">
    <div class="application-settings-form w-full">
        <SettingsSection id="server-swarm-section" title="Docker Swarm" helper="Legacy Docker Swarm role configuration for this server.">
            {#snippet actions()}
                <DeprecatedBadge />
            {/snippet}

            <Callout type="warning" title="Docker Swarm support is deprecated">
                {deprecation}
                <a class="font-medium underline" href="https://coolify.io/docs/knowledge-base/docker/swarm" target="_blank">Read the migration guidance.</a>
            </Callout>

            {#if !canUseSwarm}
                <Callout type="info" title="Unavailable for new teams" class="mt-4">
                    Docker Swarm cannot be enabled because this team has no existing Swarm resources.
                </Callout>
            {/if}

            <div class="mt-4 grid gap-4 lg:grid-cols-2">
                <Listbox id="isSwarmManager" label="Manager role" helper="Managers control scheduling and cluster state."
                    disabled={!canUseSwarm || saved.isSwarmWorker || !canUpdate} bind:value={manager} {onchange}
                    options={[
                        { value: 'false', label: 'Not a Swarm manager' },
                        { value: 'true', label: 'Swarm manager' },
                    ]} />
                <Listbox id="isSwarmWorker" label="Worker role" helper="Workers run tasks assigned by a Swarm manager."
                    disabled={!canUseSwarm || saved.isSwarmManager || !canUpdate} bind:value={worker} {onchange}
                    options={[
                        { value: 'false', label: 'Not a Swarm worker' },
                        { value: 'true', label: 'Swarm worker' },
                    ]} />
            </div>
        </SettingsSection>
    </div>
</ServerLayout>
