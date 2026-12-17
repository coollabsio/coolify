<script lang="ts">
    // The vulnerabilities route of livewire/project/{application,database,service}/configuration.blade.php
    // (Sections\VulnerabilitiesSection): the image-scan findings, the packages, and the scan settings of the resource.
    import Packages from '@/components/image-scan/Packages.svelte';
    import ScanSettings, { type ScanSettingsState } from '@/components/image-scan/ScanSettings.svelte';
    import Vulnerabilities from '@/components/image-scan/Vulnerabilities.svelte';
    import type { SectionResource } from '../section';

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            resourceType: 'application' | 'database' | 'service';
            resourceUuid: string;
            scanSettings: { scopeUuid: string; initial: ScanSettingsState };
        };
    } = $props();
</script>

<div class="flex flex-col gap-6">
    <Vulnerabilities resourceType={sectionProps.resourceType} resourceUuid={sectionProps.resourceUuid} />
    <Packages resourceType={sectionProps.resourceType} resourceUuid={sectionProps.resourceUuid} />
    <ScanSettings scopeType={sectionProps.resourceType} scopeUuid={sectionProps.scanSettings.scopeUuid} initial={sectionProps.scanSettings.initial} />
</div>
