<div>
    <x-slot:title>
        Update Settings | Coolify
    </x-slot>

    <x-settings.layout>
        <form wire:submit="submit" class="application-settings-form flex min-w-0 flex-col gap-6">
            {{-- Exclude is_auto_update_enabled (instantSave) so the bar does not flash. --}}
            <x-unsaved-bar action="submit" targets="update_check_frequency,auto_update_frequency,update_channel,update_custom_tag,docker_registry_url" />

            <x-application.settings-section title="Updates"
                helper="Install the latest Coolify version manually when an update is available.">
                <x-slot:actions>
                    <livewire:upgrade :full-button="true" key="settings-upgrade" />
                    <x-forms.button type="button" wire:click="checkManually">
                        <x-reicon name="refresh" class="size-3.5" />
                        Check now
                    </x-forms.button>
                </x-slot:actions>
                <div class="grid gap-4 lg:grid-cols-2">
                    {{-- Not live: a live update clears the dirty state, so the unsaved bar never opened for a channel change. --}}
                    <x-forms.listbox id="update_channel" label="Channel" :options="[
                        ['value' => 'stable', 'label' => 'Stable', 'description' => 'Stable releases'],
                        ['value' => 'preview', 'label' => 'Preview', 'description' => 'Betas and release candidates, then the stable release'],
                        ['value' => 'nightly', 'label' => 'Nightly', 'description' => 'Early access to the next version, two builds each day. Less tested'],
                        ['value' => 'custom', 'label' => 'Custom image', 'description' => 'A pinned image, such as the build of a pull request'],
                    ]"
                        helper="The versions this instance upgrades to." />

                    <div x-show="$wire.update_channel === 'custom'" @if ($update_channel !== 'custom') x-cloak @endif>
                        <x-forms.input required id="update_custom_tag" label="Image tag" placeholder="pr-1234"
                            x-bind:required="$wire.update_channel === 'custom'"
                            helper="A tag of ghcr.io/coollabsio/coolify, such as pr-1234 for the build of pull request 1234." />
                    </div>
                    <div x-show="$wire.update_channel !== 'custom'" @if ($update_channel === 'custom') x-cloak @endif
                        class="hidden lg:block"></div>

                    <div x-show="$wire.update_channel === 'stable'" @if ($update_channel !== 'stable') x-cloak @endif
                        class="lg:col-span-2">
                        <x-callout type="info" title="Try the next version early">
                            The Nightly channel installs a build of the next version two times each day.
                            Nightly builds get less testing and can break this instance.
                        </x-callout>
                    </div>
                    <div x-show="$wire.update_channel === 'nightly'" @if ($update_channel !== 'nightly') x-cloak @endif
                        class="lg:col-span-2">
                        <x-callout type="danger" title="Nightly builds can break this instance">
                            Nightly builds are untested builds of the next version. Things can break at any time and
                            breaking changes are possible, including database changes a stable release does not expect.
                            Back up first and use nightly only on an instance you can rebuild. After switching back to stable,
                            the instance keeps getting the nightlies of its version until that version is released as stable.
                        </x-callout>
                    </div>
                    <div x-show="$wire.update_channel === 'custom'" @if ($update_channel !== 'custom') x-cloak @endif
                        class="lg:col-span-2">
                        <x-callout type="danger" title="A custom image can break this instance">
                            The image installs only when you upgrade to it here, and automatic updates pause until you
                            switch back to a channel. Pull request builds are untested and can include database changes
                            a later release does not expect.
                        </x-callout>
                    </div>

                    <x-forms.input required id="update_check_frequency" label="Check frequency"
                        placeholder="0 * * * *"
                        helper="A cron expression or preset such as hourly, daily, weekly, monthly, or yearly." />

                    <x-forms.listbox id="docker_registry_url" label="Docker registry" :options="[
                        ['value' => 'docker.io', 'label' => 'Docker Hub'],
                        ['value' => 'ghcr.io', 'label' => 'GitHub Container Registry'],
                    ]"
                        helper="Switch registries if the current source is rate limited." />

                    @if (!is_null(config('constants.coolify.autoupdate', null)))
                        <x-forms.listbox disabled id="is_auto_update_enabled" label="Automatic updates"
                            helper="Controlled by the AUTOUPDATE environment variable." :options="[
                                ['value' => true, 'label' => 'Enabled'],
                                ['value' => false, 'label' => 'Disabled'],
                            ]" />
                    @else
                        <x-forms.listbox id="is_auto_update_enabled" label="Automatic updates"
                            onChange="instantSave" :options="[
                                ['value' => true, 'label' => 'Enabled'],
                                ['value' => false, 'label' => 'Disabled'],
                            ]" />
                    @endif

                    @if (is_null(config('constants.coolify.autoupdate', null)) && $is_auto_update_enabled)
                        <x-forms.input required id="auto_update_frequency" label="Update frequency"
                            placeholder="0 0 * * *"
                            helper="Cron expression or preset for installing updates." />
                    @else
                        <x-forms.input label="Update frequency" disabled placeholder="Disabled" />
                    @endif
                </div>
            </x-application.settings-section>

            @if ($postgres)
                <x-application.settings-section title="Instance database"
                    helper="The PostgreSQL database that stores the data of this Coolify instance.">
                    <div class="flex flex-col gap-4">
                        <div class="grid gap-4 lg:grid-cols-2">
                            <x-forms.input label="PostgreSQL version" readonly :value="$postgres['version']" />
                            @if ($postgres['supportedUntil'])
                                <x-forms.input label="Supported until" readonly :value="$postgres['supportedUntil']" />
                            @endif
                        </div>
                        @if ($postgres['upgrade'])
                            <x-callout :type="$postgres['isSupportEnding'] ? 'warning' : 'info'"
                                title="PostgreSQL {{ $postgres['upgrade']['major'] }} is available">
                                @if ($postgres['isSupportEnding'])
                                    Your version gets no security fixes after {{ $postgres['supportedUntil'] }}.
                                @else
                                    The upgrade is optional.
                                @endif
                                The upgrade runs in the terminal of the Coolify server. The dashboard is
                                unavailable during the upgrade, but your applications keep running. Let active deployments
                                finish first and read the
                                <a href="https://coolify.io/docs/core/instance-management/update-coolify-database"
                                    class="font-medium underline" target="_blank" rel="noopener noreferrer">upgrade guide</a>.
                            </x-callout>
                            <x-forms.copy-input label="Run as root on the Coolify server"
                                :text="$postgres['upgrade']['command']" />
                        @endif
                    </div>
                </x-application.settings-section>
            @endif
        </form>
    </x-settings.layout>
</div>
