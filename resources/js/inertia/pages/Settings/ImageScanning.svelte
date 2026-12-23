<script lang="ts">
    // livewire/image-scan/instance-image-scanning.blade.php (Web\ImageScan\ImageScanningSettingsController::instance):
    // the default scan rules of every team.
    import ScanSettings, { type ScanSettingsState } from '@/components/image-scan/ScanSettings.svelte';
    import SettingsLayout from '@/components/settings/SettingsLayout.svelte';

    let { scanSettings }: { scanSettings: { initial: ScanSettingsState } } = $props();
</script>

<SettingsLayout>
    <div class="application-settings-form flex min-w-0 flex-col gap-6">
        <ScanSettings scopeType="instance" initial={scanSettings.initial} />
    </div>
</SettingsLayout>
