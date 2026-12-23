<script lang="ts">
    // livewire/team/danger-zone.blade.php (App\Http\Controllers\Web\Team\TeamDangerZoneController).
    import { router } from '@inertiajs/svelte';
    import TeamLayout, { type TeamLayoutProps } from '@/components/team/TeamLayout.svelte';
    import AppLink from '@/components/ui/AppLink.svelte';
    import Button from '@/components/ui/Button.svelte';
    import DangerZone from '@/components/ui/DangerZone.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { submitConfirmation, type ConfirmationPayload } from '@/lib/confirmation';

    type State = 'notOwner' | 'defaultTeam' | 'lastOrPersonal' | 'subscription' | 'deletable' | 'blocked';

    let { teamLayout, team, deletionState, subscriptionUrl, blockers, canDelete, resources }: {
        teamLayout: TeamLayoutProps;
        team: { id: number; name: string };
        deletionState: State;
        subscriptionUrl: string;
        blockers: { label: string; href: string }[];
        canDelete: boolean;
        resources: { type: string; name: string; href: string }[] | null;
    } = $props();

    let refreshing = $state(false);
    function refresh(): void {
        router.post('/team/danger/refresh', { teamId: team.id }, {
            preserveScroll: true,
            preserveState: true,
            onStart: () => (refreshing = true),
            onFinish: () => (refreshing = false),
        });
    }

    function deleteTeam(payload: ConfirmationPayload) {
        return submitConfirmation('/team/danger/delete', payload, { data: { teamId: team.id } });
    }
</script>

<TeamLayout layout={teamLayout}>
    <div class="application-settings-form">
        <SettingsSection id="team-danger-zone" title="Danger zone" helper="Destructive actions for this team cannot be undone.">
            <DangerZone title="Delete team">
                {#if deletionState === 'notOwner'}
                    <p>
                        Only team owners can delete this team.
                    </p>
                {:else if deletionState === 'defaultTeam'}
                    <p>
                        The default team cannot be deleted.
                    </p>
                {:else if deletionState === 'lastOrPersonal'}
                    <p>
                        Your last or personal team cannot be deleted.
                    </p>
                {:else if deletionState === 'subscription'}
                    <p>
                        Cancel your <AppLink class="font-medium text-coollabs hover:underline dark:text-brand-light" href={subscriptionUrl}>subscription</AppLink>
                        before deleting this team.
                    </p>
                {:else if deletionState === 'deletable'}
                    <p>
                        Permanently delete <strong class="font-semibold text-black dark:text-fg">{team.name}</strong>
                        from Coolify. This action cannot be undone.
                    </p>
                    <ul class="space-y-1 text-xs">
                        <li>• All members will lose access to this team.</li>
                        <li>• This team cannot be restored from Coolify after deletion.</li>
                    </ul>
                {:else}
                    <p>
                        This team still owns:
                    </p>
                    <ul class="space-y-1">
                        {#each blockers as blocker (blocker.href)}
                            <li>
                                <AppLink class="font-medium text-coollabs hover:underline dark:text-brand-light" href={blocker.href}>
                                    {blocker.label}
                                </AppLink>
                            </li>
                        {/each}
                    </ul>
                    <p>
                        Remove or move these resources before deleting the team.
                    </p>
                {/if}
                {#snippet action()}
                    {#if deletionState === 'deletable'}
                        <ModalConfirmation title="Confirm Team Deletion?" buttonTitle="Delete team"
                            isErrorButton onsubmit={deleteTeam}
                            actions={['The current team will be permanently deleted from Coolify and the database.']}
                            confirmationText={team.name}
                            confirmationLabel="Enter the team name to confirm permanent deletion"
                            shortConfirmationLabel="Team name" confirmWithPassword={false}
                            step2ButtonText="Permanently Delete" disabled={!canDelete} authDisabled={!canDelete} />
                    {:else}
                        <Button isError disabled tooltip="Resolve the requirements shown before deleting this team.">
                            Delete team
                        </Button>
                    {/if}
                {/snippet}
            </DangerZone>

            {#if resources}
                <div class="mt-4 overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]">
                    <div class="flex items-center justify-between gap-3 border-b border-neutral-200 px-3 py-2 dark:border-white/[0.08]">
                        <h5 class="text-sm font-medium text-black dark:text-fg">Resources</h5>
                        <Button onclick={refresh} loading={refreshing}>
                            <Reicon name="refresh" class="size-3.5" />
                            Refresh
                        </Button>
                    </div>
                    <table class="w-full text-left text-sm">
                        <thead class="bg-neutral-50 text-[11px] uppercase tracking-wide text-neutral-500 dark:bg-coolgray-100 dark:text-fg-dim">
                            <tr>
                                <th class="px-3 py-2 font-medium">Resource</th>
                                <th class="px-3 py-2 font-medium">Name</th>
                            </tr>
                        </thead>
                        <tbody class="divide-y divide-neutral-200 dark:divide-white/[0.08]">
                            {#each resources as resource (resource.href)}
                                <tr class="text-[13px] text-neutral-600 hover:bg-neutral-50 dark:text-fg-dim dark:hover:bg-white/[0.03]">
                                    <td>
                                        <a class="block px-3 py-2.5" href={resource.href} target="_blank" rel="noopener noreferrer">{resource.type}</a>
                                    </td>
                                    <td>
                                        <a class="block px-3 py-2.5 font-medium text-black dark:text-fg" href={resource.href}
                                            target="_blank" rel="noopener noreferrer">{resource.name}</a>
                                    </td>
                                </tr>
                            {/each}
                        </tbody>
                    </table>
                </div>
            {/if}
        </SettingsSection>
    </div>
</TeamLayout>
