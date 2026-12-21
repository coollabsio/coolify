<x-application.settings-section title="Image scanning"
    description="Scan the images on this server for known vulnerabilities. You can change this later in the security settings of the server.">
    <x-forms.listbox id="scan_images" label="Scan images for vulnerabilities"
        helper="By default, scans use up to 1 CPU and 1 GB of memory while they run. The vulnerability database and scanner images use about 4.5 GB of disk space. Allow extra space for saved package lists and temporary space for one image."
        :options="[
            ['value' => 'off', 'label' => 'Off'],
            ['value' => 'on', 'label' => 'On'],
        ]" />
</x-application.settings-section>
