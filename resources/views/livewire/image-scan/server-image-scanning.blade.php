<div>
    <x-slot:title>
        {{ data_get_str($server, 'name')->limit(10) }} > Vulnerabilities | Coolify
    </x-slot>

    <livewire:server.navbar :server="$server" />

    @php
        $costText = "Scans use up to {$cpuLimit} CPU and {$memoryLimit} of memory while they run. The vulnerability database and scanner images use about 4.5 GB of disk space. Allow extra space for saved package lists and temporary space for one image.";
        $pullState = match ($prepareState) {
            'pulling' => 'running',
            'updating_database', 'ready' => 'success',
            'failed' => in_array($failedStep, ['pulling', 'setup', 'connection', 'busy'], true) ? 'error' : 'success',
            default => 'idle',
        };
        $databaseState = match ($prepareState) {
            'pulling' => 'pending',
            'updating_database' => 'running',
            'ready' => 'success',
            'failed' => $failedStep === 'updating_database' ? 'error' : 'pending',
            default => 'idle',
        };
        $sectionHelper = collect([
            'Scan the images on this server for known vulnerabilities before and after deployments, and again at each rescan. Coolify also scans the operating system packages of the server at each rescan.',
            "Scanner tools: {$toolVersions}.",
            'Coolify downloads the latest vulnerability database at each rescan, between 02:00 and 05:00 server time, and before a scan when the database is older than 3 days.'
                .($builtAt ? ' Database built ' . $builtAt->diffForHumans() . '.' : ''),
            $diskUsed ? "Disk used by scanner data: {$diskUsed}." : null,
            $costText,
        ])->filter()->map(fn (string $line) => e($line))->implode('<br><br>');
    @endphp

    <div
        class="server-settings-workspace application-settings-workspace mt-4 grid w-full max-w-none min-w-0 gap-8 lg:mt-0 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
        <x-server.sidebar :server="$server" activeMenu="security" activeSubMenu="vulnerabilities" />

        <div class="application-settings-form flex w-full min-w-0 flex-col gap-6">

            <x-application.settings-section id="server-image-scanning-section" title="Image scanning"
                :helper="$sectionHelper">
                @can('update', $server)
                    <x-slot:actions>
                        @if ($enabled && ($prepareState === null || $prepareState === 'failed'))
                            <x-forms.button type="button" wire:click="prepareScanner">
                                {{ $prepareState === 'failed' ? 'Try again' : 'Get scanner' }}
                            </x-forms.button>
                        @endif
                        {{-- Disabling forgets the cached state, but the files stay on the server. --}}
                        @if (! $enabled || $hasScannerData)
                            <x-modal-confirmation title="Delete scanner data?" buttonTitle="Delete scanner data"
                                isErrorButton submitAction="deleteScannerData" temporaryDisableTwoStepConfirmation
                                :confirmWithText="false" :confirmWithPassword="false" :actions="[
                                    'Coolify removes the stored SBOMs, the vulnerability database, and the scanner images from this server.',
                                    'Scan results in Coolify stay. The next scan gets the scanner again.',
                                ]"
                                step2ButtonText="Delete scanner data" />
                        @endif
                        <div wire:key="image-scanning-change-{{ $enabled ? 'on' : 'off' }}">
                            <x-modal-confirmation
                                title="{{ $enabled ? 'Disable image scanning?' : 'Enable image scanning?' }}"
                                buttonTitle="{{ $enabled ? 'Disable' : 'Enable' }}"
                                submitAction="{{ $enabled ? 'disable' : 'enable' }}"
                                warningMessage="{{ $enabled ? 'New deployments and running images on this server are no longer checked for vulnerabilities. You can enable it again at any time.' : 'Scans run on this server and use its resources. You can disable it again at any time.' }}"
                                temporaryDisableTwoStepConfirmation :confirmWithText="false"
                                :confirmWithPassword="false" :actions="$enabled
                                    ? ['Coolify stops scanning the images and the operating system packages of this server.', 'Scan results and scanner data on the server stay.']
                                    : [$costText]"
                                step2ButtonText="{{ $enabled ? 'Disable image scanning' : 'Enable image scanning' }}"
                                :isHighlightedButton="! $enabled" />
                        </div>
                    </x-slot:actions>
                @endcan
                @if (! $enabled)
                    <x-empty size="sm" icon-name="shield-alert" :title="'Image scanning is off for '.$server->name.'.'"
                        description="{{ $costText }}">
                        @cannot('update', $server)
                            <x-slot:actions>
                                <span class="text-[13px] text-neutral-500 dark:text-fg-faint">Ask a team admin to turn it
                                    on.</span>
                            </x-slot:actions>
                        @endcannot
                    </x-empty>
                @elseif ($prepareState !== 'ready')
                    <div class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.08] dark:border-white/[0.08]">
                        <x-checkpoint-item title="Get scanner" icon="download" :status="$pullState"
                            :description="match ($pullState) {
                                'running' => 'Pulling the scanner images.',
                                'success' => 'The scanner images are on this server.',
                                'error' => match ($failedStep) {
                                    'setup' => 'Coolify could not set up the scanner storage on the server. Check that the SSH user can run Docker commands.',
                                    'connection' => 'Coolify could not connect to the server. Check that the server is reachable, then try again.',
                                    'busy' => 'A scan used the server the whole time. Try again when the scans are complete.',
                                    default => 'Coolify could not pull the scanner images. Check that the server can reach ' . $registries . '.',
                                },
                                default => 'Not done yet.',
                            }" />
                        <x-checkpoint-item title="Update database" icon="database" :status="$databaseState"
                            :description="match ($databaseState) {
                                'running' => 'Downloading the vulnerability database.',
                                'success' => $builtAt ? 'Database built ' . $builtAt->diffForHumans() . '.' : 'The vulnerability database is up to date.',
                                'error' => 'Coolify could not download the vulnerability database.',
                                default => 'Not done yet.',
                            }" />
                    </div>
                @endif
                <div @class([
                    'mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]' => ! $enabled || $prepareState !== 'ready',
                ])>
                    @php
                        $cannotUpdate = auth()->user()->cannot('update', $server);
                    @endphp
                    <x-application.settings-subsection id="image-rescan-section" title="Rescans"
                        helper="A rescan checks the images that run on this server again with the newest vulnerability database, between 02:00 and 05:00 server time. It finds vulnerabilities that became known after the deployment. Coolify does not run the scanner again for an image when the image and the database did not change. A failed rescan runs again the next day."
                        first>
                        <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
                            <x-forms.listbox id="rescanDays" label="Rescan frequency" onChange="$commit"
                                :disabled="$cannotUpdate"
                                helper="With Never, Coolify scans images only at deployments and when you start a scan. Results get old, and you get no alerts for new vulnerabilities in images that run. The operating system packages are scanned only after a package update."
                                :options="$rescanOptions" />
                        </div>
                    </x-application.settings-subsection>
                    <x-application.settings-subsection id="image-scan-limits-section" title="Scanner limits"
                        helper="Limits of each scanner step on this server. Raise one when a scan stops because it took too long or ran out of memory. A new limit applies to the next scan.">
                        <div class="grid gap-4 md:grid-cols-2 xl:grid-cols-4">
                            <x-forms.listbox id="scannerSyftTimeout" label="Syft time limit" onChange="$commit"
                                :disabled="$cannotUpdate"
                                helper="Time to export one local image from Docker, and time to list its packages. Large images and slow disks need more time."
                                :options="$timeoutOptions" />
                            <x-forms.listbox id="scannerGrypeTimeout" label="Grype time limit" onChange="$commit"
                                :disabled="$cannotUpdate"
                                helper="Time to check the vulnerability database, and time to match the packages of one image with it. Slow disks need more time."
                                :options="$timeoutOptions" />
                            <x-forms.listbox id="scannerCpus" label="Scanner CPU limit" onChange="$commit"
                                :disabled="$cannotUpdate"
                                helper="CPUs that each scanner step can use. Values above the CPU count of this server are not listed."
                                :options="$cpuOptions" />
                            <x-forms.listbox id="scannerMemoryMb" label="Scanner memory limit" onChange="$commit"
                                :disabled="$cannotUpdate"
                                helper="Memory that each scanner step can use. Values above the memory of this server are not listed. The server must also have this much free memory when a scan runs."
                                :options="$memoryOptions" />
                        </div>
                    </x-application.settings-subsection>
                    <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                        <livewire:image-scan.scan-settings scope-type="server" :scope-uuid="$server->uuid" :embedded="true"
                            :key="'server-image-scan-settings-'.$server->uuid" />
                    </div>
                </div>
            </x-application.settings-section>

            <livewire:server.security.host-vulnerabilities :server_uuid="$server->uuid" :key="'host-vulnerabilities-'.$server->uuid" />
        </div>
    </div>
</div>
