<script lang="ts">
    // livewire/server/new/partials/image-scanning.blade.php (Concerns\SetsImageScanning).
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';

    let { value = $bindable('off') }: { value: ListboxValue } = $props();
</script>

<SettingsSection title="Image scanning"
    description="Scan the images on this server for known vulnerabilities. You can change this later in the security settings of the server.">
    <Listbox id="scan_images" label="Scan images for vulnerabilities" bind:value
        helper="By default, scans use up to 1 CPU and 1 GB of memory while they run. The vulnerability database and scanner images use about 4.5 GB of disk space. Allow extra space for saved package lists and temporary space for one image."
        options={[
            { value: 'off', label: 'Off' },
            { value: 'on', label: 'On' },
        ]} />
</SettingsSection>
