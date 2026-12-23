<script lang="ts">
    // livewire/image-scan/team-image-scanning.blade.php in components/team/settings-layout.blade.php
    // (Web\ImageScan\ImageScanningSettingsController::team): the scan rules and ignores of the team.
    import ScanSettings, { type ScanSettingsState } from '@/components/image-scan/ScanSettings.svelte';
    import TeamLayout, { type TeamLayoutProps } from '@/components/team/TeamLayout.svelte';

    let { teamLayout, scanSettings }: {
        teamLayout: TeamLayoutProps;
        scanSettings: { scopeType: 'team'; scopeUuid: string; initial: ScanSettingsState };
    } = $props();
</script>

<TeamLayout layout={teamLayout}>
    <div class="application-settings-form flex flex-col gap-6">
        {#key scanSettings.scopeUuid}
            <ScanSettings scopeType="team" scopeUuid={scanSettings.scopeUuid} initial={scanSettings.initial} />
        {/key}
    </div>
</TeamLayout>
