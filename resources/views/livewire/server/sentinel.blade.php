@php
    $sentinelUnavailableReason = $server->sentinelUnavailableReason();
    $sentinelStatusLabel = $sentinelUnavailableReason ? 'Unavailable' : match ($sentinelStatus) {
        'restarting' => 'Restarting',
        'waiting' => 'Waiting for first report',
        'in_sync' => 'In sync',
        default => 'Out of sync',
    };
    $sentinelStatusType = $sentinelUnavailableReason ? 'neutral' : match ($sentinelStatus) {
        'in_sync' => 'success',
        'out_of_sync' => 'warning',
        default => 'neutral',
    };
@endphp

<div class="application-settings-form flex w-full flex-col gap-6" wire:poll.10s="refreshSentinelStatus">
    <form wire:submit.prevent="submit" class="contents">
        {{-- Scope dirty tracking to savable form fields only. Without wire:target,
             Livewire compares the entire component snapshot — so dev-only x-init
             `$wire.set('sentinelCustomDockerImage', …)` (and similar) briefly
             flashes this bar on every page open. --}}
        <x-unsaved-bar action="submit"
            targets="sentinelCustomUrl,sentinelToken,logArchiveMaxFileMb,logArchiveMaxTotalMb,logArchiveRetentionDays" />

        <x-application.settings-section id="server-sentinel-overview-section" title="Sentinel"
            helper="Monitor server and container health while collecting historical metrics.">
            <x-slot:actions>
                <div class="flex items-center gap-2">
                    <x-status-badge :status="$sentinelStatusLabel" :type="$sentinelStatusType" />
                    @unless ($sentinelUnavailableReason)
                        <x-forms.button wire:click="restartSentinel" canGate="update"
                            :canResource="$server">
                            <x-reicon name="refresh" class="size-3.5" />
                            {{ $sentinelStatus === 'in_sync' ? 'Restart' : 'Sync' }}
                        </x-forms.button>
                    @endunless
                </div>
            </x-slot:actions>

            @if ($server->isBuildServer() && ! $server->isSwarm())
                <div class="flex flex-wrap items-center justify-between gap-3">
                    <p class="text-sm text-neutral-500 dark:text-fg-dim">
                        Sentinel is optional on build servers. Turn it on to collect CPU, memory, network, and disk metrics during builds.
                    </p>
                    @can('manageSentinel', $server)
                        <x-forms.button wire:click="toggleBuildServerSentinel">
                            {{ $server->settings->is_build_server_sentinel_enabled ? 'Turn off Sentinel' : 'Turn on Sentinel' }}
                        </x-forms.button>
                    @endcan
                </div>
            @endif

            @if ($sentinelUnavailableReason)
                <p class="text-sm text-neutral-500 dark:text-fg-dim">{{ $sentinelUnavailableReason }}</p>
            @elseif ($sentinelStatus === 'out_of_sync')
                <x-callout type="warning" title="Sentinel is out of sync">
                    <div class="space-y-3">
                        <p>Sentinel has not reported within the expected interval. Check these items before syncing again:</p>
                        @if ($sentinelPushProblem = $server->sentinelPushProblem())
                            <p><span class="font-medium">Last error:</span> <code class="break-all">{{ $sentinelPushProblem }}</code></p>
                        @endif
                        <ul class="list-disc space-y-1 pl-4">
                            <li>Confirm that the <code>coolify-sentinel</code> container is running.</li>
                            <li>
                                <a class="font-medium underline underline-offset-2"
                                    href="{{ route('server.sentinel.logs', ['server_uuid' => $server->uuid]) }}"
                                    wire:navigate>Open Sentinel logs</a>
                                and review recent connection or push errors.
                            </li>
                            <li>Confirm that the Coolify URL and Sentinel token match this configuration.</li>
                        </ul>

                        @if ($isSentinelPullEnabled)
                            <p>Coolify reads Sentinel reports over SSH. Confirm that the SSH connection works and that Sentinel is up to date.</p>
                        @elseif ($server->isLocalhost())
                            <p>Sync Sentinel to recreate it on the Coolify Docker network.</p>
                        @else
                            <div class="space-y-2">
                                <p>The remote server needs outbound access to this Coolify URL. Sentinel reporting does not require an inbound listening port.</p>
                                @if (filled($sentinelCustomUrl))
                                    <p>
                                        From the remote server, test
                                        <code class="break-all">curl -fsS {{ escapeshellarg(rtrim($sentinelCustomUrl, '/') . '/api/health') }}</code>.
                                    </p>
                                @else
                                    <p>Set a reachable Coolify URL before syncing Sentinel.</p>
                                @endif
                                <p>Check DNS, TLS certificates, outbound firewall rules, and proxy settings.</p>
                            </div>
                        @endif
                    </div>
                </x-callout>
            @elseif ($sentinelStatus === 'in_sync')
                <p class="text-sm text-neutral-500 dark:text-fg-dim">
                    Sentinel is connected and reporting server health to this Coolify instance.
                </p>
            @elseif ($sentinelStatus === 'restarting')
                <p class="text-sm text-neutral-500 dark:text-fg-dim">Sentinel is restarting.</p>
            @else
                <p class="text-sm text-neutral-500 dark:text-fg-dim">Sentinel started and is waiting for its first authenticated report.</p>
            @endif
        </x-application.settings-section>

        @unless ($sentinelUnavailableReason)
            <x-application.settings-section id="server-sentinel-connection-section" title="Connection"
                helper="Configure how Sentinel authenticates with and reports to Coolify.">
                <x-slot:actions>
                    <div class="flex items-center gap-2">
                        @can('manageSentinel', $server)
                            <x-modal-confirmation title="Restore default Sentinel configuration?"
                                buttonTitle="Restore defaults" submitAction="restoreDefaultConfiguration"
                                :actions="[
                                    'Restore the generated Coolify URL and default collection settings.',
                                    'Clear debug logging and the development image override.',
                                    'The Sentinel token and metrics setting will be preserved.',
                                    'Restart Sentinel to apply the restored configuration.',
                                ]" warningMessage="Your custom Sentinel configuration will be replaced with Coolify defaults."
                                :confirmWithText="false" :confirmWithPassword="false"
                                step2ButtonText="Restore defaults" />
                        @endcan
                        <x-forms.button canGate="update" :canResource="$server"
                            wire:click="regenerateSentinelToken">
                            Regenerate token
                        </x-forms.button>
                    </div>
                </x-slot:actions>
                <div class="flex flex-col gap-4">
                    @if ($this->isPushUrlInsecure())
                        <x-callout type="warning" title="Sentinel reports over plain HTTP">
                            Sentinel sends its token with every report. Over HTTP, the token and the server data are not
                            encrypted on the network. Set an HTTPS Coolify URL.
                        </x-callout>
                    @endif
                    <div class="grid gap-4 lg:grid-cols-2">
                        <x-forms.listbox canGate="update" :canResource="$server" id="isSentinelPullEnabled"
                            label="Report mode" onChange="instantSave"
                            helper="Pull: Coolify reads Sentinel data over SSH. Use this when the server cannot reach Coolify (for example, Coolify is on a private network)."
                            :options="[
                                ['value' => false, 'label' => 'Push: Sentinel sends reports to Coolify'],
                                ['value' => true, 'label' => 'Pull: Coolify reads reports over SSH'],
                            ]" />
                        @unless ($isSentinelPullEnabled)
                            <x-forms.input canGate="update" :canResource="$server" id="sentinelCustomUrl"
                                required label="Coolify URL"
                                helper="Public URL used by Sentinel to reach this Coolify instance." />
                        @endunless
                        <x-forms.input canGate="update" :canResource="$server" type="password"
                            id="sentinelToken" label="Sentinel token" required
                            helper="Authentication token used by Sentinel." />
                    </div>
                </div>
            </x-application.settings-section>

            <x-application.settings-section id="server-sentinel-container-logs-section" title="Container logs"
                helper="Sentinel saves the logs of each Coolify container on the server, so you can read them on the Logs page after the container is removed. When you turn this off, the saved logs are deleted. The size and retention limits need Sentinel 1.1.8 or later.">
                <div class="flex flex-col gap-4">
                    <div class="max-w-xs">
                        <x-forms.listbox canGate="update" :canResource="$server" id="isContainerLogArchiveEnabled"
                            label="Keep logs of removed containers" onChange="instantSave" :options="[
                                ['value' => true, 'label' => 'Enabled'],
                                ['value' => false, 'label' => 'Disabled'],
                            ]" />
                    </div>
                    @if ($isContainerLogArchiveEnabled)
                        <div class="grid gap-4 lg:grid-cols-3">
                            <x-forms.input canGate="update" :canResource="$server" type="number" min="1" max="1024"
                                id="logArchiveMaxFileMb" label="File size limit (MB)" required
                                helper="Size at which the log file of a container is rotated. One rotated file is kept." />
                            <x-forms.input canGate="update" :canResource="$server" type="number" min="1" max="102400"
                                id="logArchiveMaxTotalMb" label="Total size limit (MB)" required
                                helper="Total size of all log files. Sentinel deletes the oldest files above it." />
                            <x-forms.input canGate="update" :canResource="$server" type="number" min="1" max="365"
                                id="logArchiveRetentionDays" label="Retention (days)" required
                                helper="Sentinel deletes log files that were not written for this many days." />
                        </div>
                    @endif
                </div>
            </x-application.settings-section>

            @if (isDev())
                <x-application.settings-section id="server-sentinel-development-section"
                    title="Development overrides"
                    helper="Local testing controls that are unavailable in production.">
                    <div class="grid gap-4 lg:grid-cols-2">
                        <x-forms.listbox id="isSentinelDebugEnabled" label="Debug logging"
                            onChange="instantSave" :options="[
                                ['value' => false, 'label' => 'Standard logging'],
                                ['value' => true, 'label' => 'Enable debug logging'],
                            ]" />
                        <div x-data="{
                            customImage: localStorage.getItem('sentinel_custom_docker_image_{{ $server->uuid }}') || '',
                            async applyCustomImage() {
                                localStorage.setItem('sentinel_custom_docker_image_{{ $server->uuid }}', this.customImage);
                                await $wire.set('sentinelCustomDockerImage', this.customImage || null);
                                await $wire.restartSentinel();
                            }
                        }"
                            @sentinel-defaults-restored.window="localStorage.removeItem('sentinel_custom_docker_image_{{ $server->uuid }}'); customImage = ''"
                            {{-- Only hydrate Livewire when a real override exists. Unconditional
                                 $wire.set('', null→'') on every open marks the component dirty and
                                 flashes the unsaved bar until the round-trip completes. --}}
                            x-init="if (customImage) { $wire.set('sentinelCustomDockerImage', customImage) }">
                            <div class="flex items-end gap-2">
                                <div class="min-w-0 flex-1">
                                    <x-forms.input canGate="update" :canResource="$server" x-model="customImage"
                                        placeholder="sentinel:latest" label="Custom Docker image"
                                        helper="Leave empty to use the default Sentinel image." />
                                </div>
                                <x-forms.button canGate="update" :canResource="$server"
                                    x-on:click="applyCustomImage()">
                                    Apply and restart
                                </x-forms.button>
                            </div>
                        </div>
                    </div>
                </x-application.settings-section>
            @endif
        @endunless
    </form>
</div>
