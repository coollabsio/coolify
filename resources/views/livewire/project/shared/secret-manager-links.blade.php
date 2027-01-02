<div class="mt-8">
    @php
        $secretManagerDescription = 'Reference remote secrets in your environment variables with {{vault.KEY}}. Values are fetched at deployment time and are never stored in the Coolify database. Changing the source does not re-check existing references — missing keys fail the next deployment.';
        $removeSourceWarning = 'Existing {{vault.*}} reference variables will fail the next deployment until they are removed too.';
    @endphp
    <x-application.settings-section title="Secret manager" :description="$secretManagerDescription">

        @if ($unavailable)
            <p class="text-sm text-warning">Access to this source has been revoked for this environment.</p>
        @endif

        @if (! $link && $availableTokens->isEmpty())
            @can('viewAny', \App\Models\IntegrationToken::class)
                <x-empty title="No tokens available for this environment"
                    description="Add a Doppler, Infisical, or HashiCorp Vault token or allow access to this environment."
                    icon-name="keys" size="sm">
                    <x-slot:actions>
                        <a class="button" href="{{ route('security.integration-tokens') }}" {{ wireNavigate() }}>
                            Integration tokens
                        </a>
                    </x-slot:actions>
                </x-empty>
            @else
                <x-empty title="No secret manager source" description="This resource does not use a secret manager."
                    icon-name="keys" size="sm" />
            @endcan
        @else
            @can('update', $resource)
                <div class="application-settings-form flex w-full flex-col gap-4">
                    <div class="flex items-end gap-2" wire:key="source-picker-{{ $availableTokens->pluck('id')->join('-') }}-{{ (int) $unavailable }}">
                        @if ($availableTokens->isNotEmpty() && (! $unavailable || auth()->user()->can('useTeamCredentials', $resource)))
                            <x-forms.listbox id="integration_token_uuid" :label="$unavailable ? 'Replace token' : 'Integration token'" :live="true"
                                placeholder="Select a secret manager token" :options="$availableTokens
                                    ->map(fn ($token) => [
                                        'value' => $token->uuid,
                                        'label' => $token->name.' ('.$token->providerName().')',
                                    ])
                                    ->all()" />
                        @endif
                        @if ($link)
                            <x-modal-confirmation title="Remove secret manager source?" isErrorButton
                                buttonTitle="Remove" submitAction="removeSource"
                                :actions="[$removeSourceWarning]"
                                :confirmWithText="false" :confirmWithPassword="false"
                                step1ButtonText="Remove source" />
                        @endif
                    </div>

                    @if ($link && ! $unavailable)
                        @if ($selectedToken?->provider === 'doppler')
                            @if ($selectedToken->dopplerTokenType() === 'service_account')
                                <div class="grid gap-4 lg:grid-cols-2">
                                    <x-forms.input required id="settings.project" label="Project (required)"
                                        canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                                    <x-forms.input required id="settings.config" label="Config (required)" placeholder="prd"
                                        canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                                </div>
                            @else
                                <p class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                    Project and config are fixed by this service token.
                                </p>
                            @endif
                        @elseif ($selectedToken?->provider === 'infisical')
                            <div class="grid gap-4 lg:grid-cols-3">
                                <x-forms.input required id="settings.project_id" label="Project ID"
                                    canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                                <x-forms.input required id="settings.environment" label="Environment slug"
                                    placeholder="prod" canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                                <x-forms.input id="settings.secret_path" label="Secret path" placeholder="/"
                                    canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                            </div>
                        @elseif ($selectedToken?->provider === 'vault')
                            <div class="grid gap-4 lg:grid-cols-2">
                                <x-forms.input required id="settings.mount" label="KV v2 mount" placeholder="secret"
                                    canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                                <x-forms.input required id="settings.path" label="Secret path"
                                    placeholder="my-app/production" canGate="useTeamCredentials" :canResource="$resource" wire:blur="saveSettings" />
                            </div>
                        @endif

                        <div class="flex flex-col gap-3">
                            <div class="flex items-center gap-2">
                                <x-forms.button wire:click="loadKeys" wire:target="loadKeys">
                                    {{ $keysLoaded ? 'Reload keys' : 'Browse keys' }}
                                </x-forms.button>
                                @if ($keysLoaded)
                                    <x-forms.button wire:click="importAll" wire:target="importAll" isHighlighted>
                                        Import all keys
                                    </x-forms.button>
                                @endif
                            </div>

                            @if ($keysLoaded)
                                @if (count($keys) === 0)
                                    <div class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                        No secrets found at this source.
                                    </div>
                                @else
                                    <x-forms.input label="Search keys" placeholder="Filter key names"
                                        wire:model.live.debounce.300ms="search" />
                                    <div class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.07] dark:border-white/[0.08]">
                                        @forelse ($filteredKeys as $key)
                                            <div wire:key="secret-key-{{ $key }}"
                                                class="flex items-center justify-between gap-3 px-3 py-2">
                                                <div class="flex min-w-0 flex-col">
                                                    <span class="font-mono text-[12px] text-black dark:text-fg">{{ $key }}</span>
                                                    <span class="font-mono text-[11px] text-neutral-400 dark:text-fg-dim">{{ '{{vault.'.$key.'}'.'}' }}</span>
                                                </div>
                                                @if (isset($invalidKeys[$key]))
                                                    <span class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-dim">
                                                        Not a valid variable name
                                                    </span>
                                                @else
                                                    <x-forms.button wire:click="addReference({{ \Illuminate\Support\Js::from($key) }})"
                                                        wire:target="addReference({{ \Illuminate\Support\Js::from($key) }})">
                                                        Add as variable
                                                    </x-forms.button>
                                                @endif
                                            </div>
                                        @empty
                                            <div class="px-3 py-2 text-[12px] text-neutral-500 dark:text-fg-dim">
                                                No keys match the search.
                                            </div>
                                        @endforelse
                                    </div>
                                    <p class="text-[11px] text-neutral-500 dark:text-fg-dim">
                                        Key names only — values stay in the secret manager. "Add as variable" creates
                                        <span class="font-mono">KEY={{ '{{vault.KEY}'.'}' }}</span>; you can also paste a reference
                                        into any variable value, including inside a longer string.
                                    </p>
                                @endif
                            @endif
                        </div>
                    @endif
                </div>
            @elseif (! $unavailable)
                @if ($link)
                    <div class="px-1 py-2 text-[13px] text-black dark:text-fg">
                        {{ $link->integrationToken->providerName() }}
                        <span class="text-neutral-500 dark:text-fg-dim">
                            {{ $link->integrationToken->name }} &middot; {{ $link->sourceSummary() }}
                        </span>
                    </div>
                @else
                    <x-empty title="No secret manager source" description="This resource does not use a secret manager."
                        icon-name="keys" size="sm" />
                @endif
            @endcan
        @endif

        @if ($otherSources->isNotEmpty())
            <div class="mt-6 flex flex-col gap-2">
                <div class="text-[13px] font-medium text-black dark:text-fg">Named sources</div>
                <div class="divide-y divide-neutral-200 rounded-lg border border-neutral-200 dark:divide-white/[0.07] dark:border-white/[0.08]">
                    @foreach ($otherSources as $source)
                        <div wire:key="secret-source-{{ $source->uuid }}"
                            class="flex flex-wrap items-center justify-between gap-3 px-3 py-2">
                            <div class="flex min-w-0 flex-col">
                                <span class="font-mono text-[12px] text-black dark:text-fg">{{ $source->sourceName() }}</span>
                                <span class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                    @if ($availableTokens->contains('id', $source->integration_token_id))
                                        {{ $source->integrationToken->providerName() }} &middot; {{ $source->integrationToken->name }}
                                    @else
                                        Unavailable in this environment
                                    @endif
                                </span>
                            </div>
                            <span class="font-mono text-[11px] text-neutral-400 dark:text-fg-dim">{{ $source->referenceFor('KEY') }}</span>
                        </div>
                    @endforeach
                </div>
                <p class="text-[11px] text-neutral-500 dark:text-fg-dim">
                    Reference a key of a named source with <span class="font-mono">{{ '{{vault.<source>.KEY}'.'}' }}</span>.
                    Manage these sources in <span class="font-mono">coolify.json</span> or through the API.
                </p>
            </div>
        @endif
    </x-application.settings-section>
</div>
