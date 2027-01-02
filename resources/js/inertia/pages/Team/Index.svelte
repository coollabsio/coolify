<script lang="ts">
    // livewire/team/index.blade.php in components/team/settings-layout.blade.php (App\Http\Controllers\Web\Team\TeamController).
    import ImageUpload from '@/components/profile/ImageUpload.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import TeamLayout, { type TeamLayoutProps } from '@/components/team/TeamLayout.svelte';
    import { detailsForm } from '@/lib/detailsForm.svelte';
    import { onPropReload } from '@/lib/propReload';

    type Settings = {
        name: string;
        description: string | null;
        is_mcp_server_enabled: boolean;
        is_build_server_fallback_enabled: boolean;
        is_two_factor_required: boolean;
        is_terminal_api_enabled: boolean;
    };
    type Team = Settings & { id: number; avatarUrl: string | null; initial: string };

    let { team, values, canUpdate, teamLayout, errors = {} }: {
        team: Team;
        /** The submitted values after a failed save (the Livewire properties keep them). */
        values: Partial<Record<keyof Settings, unknown>> | null;
        canUpdate: boolean;
        teamLayout: TeamLayoutProps;
        errors?: Record<string, string>;
    } = $props();

    const settingsOf = (source: Settings): Settings => ({
        name: source.name,
        description: source.description,
        is_mcp_server_enabled: source.is_mcp_server_enabled,
        is_build_server_fallback_enabled: source.is_build_server_fallback_enabled,
        is_two_factor_required: source.is_two_factor_required,
        is_terminal_api_enabled: source.is_terminal_api_enabled,
    });
    // The switch values as loaded (Livewire $loadedToggles): a save writes only the switches that changed from them.
    const togglesOf = (source: Settings) => ({
        is_mcp_server_enabled: source.is_mcp_server_enabled,
        is_build_server_fallback_enabled: source.is_build_server_fallback_enabled,
        is_two_factor_required: source.is_two_factor_required,
        is_terminal_api_enabled: source.is_terminal_api_enabled,
    });
    // svelte-ignore state_referenced_locally
    let loadedToggles = togglesOf(team);
    onPropReload('team', () => (loadedToggles = togglesOf(team)));
    const details = detailsForm('team', () => settingsOf(team), () => values);
    const { form, isDirty, isFormDirty, send } = details;

    function submit(): void {
        send('post', '/team', { teamId: team.id, ...form, loadedToggles });
    }

    // The boolean listboxes (x-forms.listbox with `value => false|true`).
    const bool = (value: boolean): string => (value ? 'true' : 'false');
    const setBool = (field: 'is_mcp_server_enabled' | 'is_build_server_fallback_enabled' | 'is_two_factor_required' | 'is_terminal_api_enabled') => (value: ListboxValue): void => {
        form[field] = value === 'true';
    };
    let mcp = $derived(bool(form.is_mcp_server_enabled));
    let fallback = $derived(bool(form.is_build_server_fallback_enabled));
    let twoFactor = $derived(bool(form.is_two_factor_required));
    let terminalApi = $derived(bool(form.is_terminal_api_enabled));

    function removeAvatar(): void {
        send('delete', '/team/avatar', { teamId: team.id });
    }
</script>

<TeamLayout layout={teamLayout}>
    <div class="flex flex-col gap-6">
        <form onsubmit={(event) => { event.preventDefault(); submit(); }} class="application-settings-form">
            <UnsavedBar dirty={isFormDirty()} saving={details.busy} onsave={submit} />
            <SettingsSection title="General" description="Manage this team's identity and shared API access.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <div class="lg:col-span-2">
                        <div class="mb-2 text-sm font-medium leading-4">Avatar</div>
                        <div class="flex items-center gap-4">
                            {#if team.avatarUrl}
                                <img src={team.avatarUrl} alt={team.name} class="size-16 rounded-xl! text-2xl shrink-0 rounded-md object-cover">
                            {:else}
                                <span class="size-16 rounded-xl! text-2xl flex shrink-0 items-center justify-center rounded-md bg-neutral-200 font-semibold text-neutral-700 dark:bg-white/[0.1] dark:text-fg">
                                    {team.initial}
                                </span>
                            {/if}
                            {#if canUpdate}
                                <ImageUpload url="/team/avatar" field="avatar" fileName="team-avatar.jpg" data={{ teamId: team.id }}
                                    hint="JPG, PNG, or WebP. Shown in the team switcher." hasImage={!!team.avatarUrl} onremove={removeAvatar} />
                            {/if}
                        </div>
                    </div>
                    <Input id="name" label="Name" required disabled={!canUpdate || details.busy} bind:value={form.name} dirty={isDirty('name')} error={errors.name} />
                    <Input id="description" label="Description" disabled={!canUpdate || details.busy} bind:value={form.description} dirty={isDirty('description')} error={errors.description} />
                    <div class="lg:col-span-2">
                        <Listbox id="is_mcp_server_enabled" label="MCP server"
                            helper="Controls whether this team's API tokens can use the instance MCP endpoint."
                            disabled={!canUpdate} bind:value={mcp} onchange={setBool('is_mcp_server_enabled')} error={errors.is_mcp_server_enabled}
                            options={[
                                { value: 'false', label: 'Disabled for this team' },
                                { value: 'true', label: 'Enabled for this team' },
                            ]} />
                    </div>
                    <div class="lg:col-span-2">
                        <Listbox id="is_terminal_api_enabled" label="Terminal API"
                            helper="Controls whether this team's terminal API tokens can run commands on servers and application containers. The Terminal API setting in Settings > Advanced must also be enabled on the instance."
                            disabled={!canUpdate} bind:value={terminalApi} onchange={setBool('is_terminal_api_enabled')} error={errors.is_terminal_api_enabled}
                            options={[
                                { value: 'false', label: 'Disabled for this team' },
                                { value: 'true', label: 'Enabled for this team' },
                            ]} />
                    </div>
                    <div class="lg:col-span-2">
                        <Listbox id="is_build_server_fallback_enabled" label="Build server fallback"
                            helper="Controls what happens when an application is configured to use a dedicated build server, but no usable build server is available."
                            disabled={!canUpdate} bind:value={fallback} onchange={setBool('is_build_server_fallback_enabled')} error={errors.is_build_server_fallback_enabled}
                            options={[
                                { value: 'true', label: 'Build on the deployment server' },
                                { value: 'false', label: 'Fail the deployment' },
                            ]} />
                    </div>
                    <div class="lg:col-span-2">
                        <Listbox id="is_two_factor_required" label="Two-factor authentication"
                            helper="When required, members without two-factor authentication must configure it before they can use this team."
                            disabled={!canUpdate} bind:value={twoFactor} onchange={setBool('is_two_factor_required')} error={errors.is_two_factor_required}
                            options={[
                                { value: 'false', label: 'Optional for members' },
                                { value: 'true', label: 'Required for all members' },
                            ]} />
                    </div>
                </div>
            </SettingsSection>
        </form>
    </div>
</TeamLayout>
