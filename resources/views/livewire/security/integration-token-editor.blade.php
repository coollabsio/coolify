<div class="w-full">
    <form class="application-settings-form flex w-full flex-col gap-4" wire:submit="save">
        <div class="grid gap-4 lg:grid-cols-2">
            <x-forms.input required id="name" label="Token name" />
            <x-forms.input readonly label="Provider" value="{{ $integrationToken->providerName() }}" />
            <div class="lg:col-span-2">
                <x-forms.input type="password" id="newToken"
                    label="{{ $integrationToken->provider === 'infisical' ? 'New client secret' : 'New API token' }}"
                    placeholder="Leave blank to keep the current token"
                    helper="{{ match ($integrationToken->provider) {
                        'infisical' => 'Paste a replacement client secret to rotate this credential. Required when you change the base URL or the client ID.',
                        'vault' => 'Paste a replacement token to rotate this credential. Required when you change the base URL or the namespace.',
                        default => 'Paste a replacement token to rotate this credential.',
                    } }}" />
            </div>
        </div>

        @if ($integrationToken->provider === 'infisical')
            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.input required id="metadata.base_url" label="Base URL"
                    placeholder="https://app.infisical.com" />
                <x-forms.input required id="metadata.client_id" label="Client ID" />
                <x-forms.input type="number" min="1" max="300" id="metadata.timeout" label="Request timeout (optional)"
                    placeholder="10" helper="Seconds to wait for each request. Increase it if your instance responds slowly." />
            </div>
        @elseif ($integrationToken->provider === 'vault')
            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.input required id="metadata.base_url" label="Base URL"
                    placeholder="https://vault.example.com:8200" />
                <x-forms.input id="metadata.namespace" label="Namespace (optional)" />
                <x-forms.input type="number" min="1" max="300" id="metadata.timeout" label="Request timeout (optional)"
                    placeholder="10" helper="Seconds to wait for each request. Increase it if your instance responds slowly." />
            </div>
        @endif

        @if ($integrationToken->provider === 'cloudflare')
            <fieldset>
                <legend class="text-sm font-medium text-black dark:text-fg">Capabilities</legend>
                <div class="mt-3 rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                    <x-forms.checkbox id="edit-dns-capability" label="DNS" domValue="dns" fullWidth
                        :disabled="in_array('tunnel', $capabilities, true)" wire:model.live="capabilities" />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Manage Cloudflare DNS records.
                    </p>
                    <x-forms.checkbox id="edit-tunnel-capability" label="Cloudflare Tunnel" domValue="tunnel" fullWidth
                        wire:model.live="capabilities" />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Create and manage tunnels for server SSH. Needs DNS.
                    </p>
                </div>
                @error('capabilities')
                    <span class="text-xs text-red-500">{{ $message }}</span>
                @enderror
            </fieldset>
        @elseif ($integrationToken->isDnsProvider())
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Capability: DNS</div>
                <p>Manage {{ \App\Models\IntegrationToken::PROVIDER_NAMES[$integrationToken->provider] ?? $integrationToken->provider }} records.</p>
            </div>
        @endif

        @if ($integrationToken->isDnsProvider())
            <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                <x-forms.checkbox id="edit-automatic-dns" label="Automatically configure DNS" fullWidth
                    wire:model.live="automaticDns" canGate="update" :canResource="$integrationToken" />
                <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                    Create DNS records automatically when a new domain has one unambiguous matching credential.
                </p>
            </div>
            @if ($integrationToken->provider === 'cloudflare')
                <div class="rounded-lg border border-neutral-200 p-1 dark:border-white/[0.08]">
                    <x-forms.checkbox id="edit-proxied-dns" label="Proxy DNS records through Cloudflare" fullWidth
                        wire:model.live="proxiedDns" canGate="update" :canResource="$integrationToken" />
                    <p class="px-2.5 pb-2 text-[11px] text-neutral-500 dark:text-fg-dim">
                        Create new DNS records with the Cloudflare proxy on (orange cloud), so the server IP is not public. Existing records keep their proxy status.
                    </p>
                </div>
            @endif
        @else
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Capability: Secrets (read-only)</div>
                <p>Coolify reads secrets from this provider at deployment time. Secret values are never stored in
                    the Coolify database.</p>
            </div>
        @endif

        @if ($integrationToken->provider === 'cloudflare' && in_array('dns', $capabilities, true))
            <div class="rounded-lg border border-neutral-200 bg-neutral-50 p-3 text-[11px] leading-5 text-neutral-600 dark:border-white/[0.08] dark:bg-white/[0.025] dark:text-fg-dim">
                <div class="font-medium text-black dark:text-fg">Required Cloudflare permissions</div>
                <ul class="list-inside list-disc">
                    <li>Zone - DNS - Edit</li>
                    <li>Zone - Zone - Read</li>
                    @if (in_array('tunnel', $capabilities, true))
                        <li>Account - Cloudflare Tunnel - Edit</li>
                    @endif
                </ul>
                <a href="{{ \App\Models\IntegrationToken::cloudflareTokenTemplateUrl($capabilities) }}"
                    target="_blank" rel="noopener noreferrer"
                    class="font-medium text-coollabs hover:underline dark:text-brand-light">
                    Create a replacement token in Cloudflare
                </a>
            </div>
        @elseif ($integrationToken->isDnsProvider())
            <x-dns-provider-token-help :provider="$integrationToken->provider" />
        @endif

        @if ($integrationToken->isDnsProvider() && in_array('dns', $capabilities, true))
            <div class="rounded-lg border border-neutral-200 dark:border-white/[0.08]">
                <div class="flex items-center justify-between gap-3 p-3">
                    <div class="text-xs text-neutral-600 dark:text-fg-dim">
                        <div class="font-medium text-black dark:text-fg">Domains this token can manage</div>
                        <div>{{ $zoneCount }} accessible {{ Str::plural('zone', $zoneCount) }}</div>
                    @if (data_get($integrationToken->metadata, 'zones_synced_at'))
                        <div>Last refreshed {{ \Carbon\Carbon::parse(data_get($integrationToken->metadata, 'zones_synced_at'))->diffForHumans() }}</div>
                    @endif
                    </div>
                    <x-forms.button type="button" wire:click="refreshZones" wire:target="refreshZones"
                        canGate="update" :canResource="$integrationToken">Refresh zones</x-forms.button>
                </div>
                @if ($zones !== [])
                    <div class="max-h-48 overflow-y-auto border-t border-neutral-200 dark:border-white/[0.08]">
                        @foreach ($zones as $zone)
                            <div wire:key="integration-token-zone-{{ $zone['id'] }}"
                                class="flex items-center justify-between gap-3 border-b border-neutral-200 px-3 py-2.5 last:border-b-0 dark:border-white/[0.08]">
                                <div class="min-w-0">
                                    <div class="truncate text-sm font-medium text-black dark:text-fg">{{ $zone['name'] }}</div>
                                    @if ($zone['account_name'])
                                        <div class="truncate text-[11px] text-neutral-500 dark:text-fg-dim">{{ $zone['account_name'] }}</div>
                                    @endif
                                </div>
                                @if ($zone['managed_records_count'] > 0)
                                    <div class="shrink-0 text-[11px] text-neutral-500 dark:text-fg-dim">
                                        {{ $zone['managed_records_count'] }} managed {{ Str::plural('record', $zone['managed_records_count']) }}
                                    </div>
                                @endif
                            </div>
                        @endforeach
                    </div>
                @endif
            </div>
        @endif

        @if ($integrationToken->isSecretManager())
            @include('livewire.security.secret-manager-environments', ['teamId' => $integrationToken->team_id])
        @endif

        <div class="flex items-center justify-between gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
            <x-modal-confirmation title="Delete integration token?" isErrorButton buttonTitle="Delete"
                submitAction="delete" :actions="['This integration token will be permanently deleted.']"
                confirmationText="{{ $integrationToken->name }}" :confirmWithPassword="false"
                step2ButtonText="Delete token" />
            <x-forms.button type="submit" wire:target="save" isHighlighted>
                Validate and save
            </x-forms.button>
        </div>
    </form>
</div>
