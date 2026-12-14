@php
    use App\Enums\HttpBasicAuthHashAlgorithm;
    use App\Enums\ProxyTypes;

    $canUpdate = auth()->user()->can('update', $application);
@endphp
<div>
    <x-application.settings-section id="application-ingress-options" title="Ingress options"
        helper="Applies to all domains of this application. Redeploy the application to apply a change.">
        @if (! $labelsManagedByCoolify)
            <x-empty size="sm" title="Ingress options are managed through labels"
                description="Container labels are managed manually for this application. Switch label management back to Coolify to configure the ingress options here."
                icon-name="globe">
                <x-slot:contents>
                    <a class="button"
                        href="{{ route('project.application.configuration', [
                            'project_uuid' => data_get($application, 'environment.project.uuid'),
                            'environment_uuid' => data_get($application, 'environment.uuid'),
                            'application_uuid' => $application->uuid,
                        ]) }}#container-labels-section"
                        {{ wireNavigate() }}>
                        Go to Container labels
                    </a>
                </x-slot:contents>
            </x-empty>
        @else
            <div class="flex flex-col gap-5">
                @unless ($isCompose)
                    <div>
                        <x-forms.listbox id="isHttpBasicAuthEnabled" label="Basic auth" onChange="saveBasicAuth"
                            helper="The proxy asks for a username and a password before a request reaches the application. Coolify supports one username and password."
                            :options="[
                                ['value' => false, 'label' => 'None'],
                                ['value' => true, 'label' => 'HTTP Basic Authentication'],
                            ]" :disabled="! $canUpdate" />
                        @if ($isHttpBasicAuthEnabled)
                            <form wire:submit="saveBasicAuth"
                                class="mt-5 grid w-full gap-4 border-t border-neutral-200 pt-5 sm:grid-cols-2 dark:border-white/[0.07]">
                                <x-unsaved-bar action="saveBasicAuth" targets="httpBasicAuthUsername,httpBasicAuthPassword" />
                                <x-forms.input id="httpBasicAuthUsername" label="Username" required autocomplete="off"
                                    canGate="update" :canResource="$application" />
                                <x-forms.input id="httpBasicAuthPassword" type="password" label="Password" required
                                    autocomplete="new-password" canGate="update" :canResource="$application" />
                            </form>
                            @php
                                $supportsArgon2id = $server->caddySupportsArgon2idBasicAuth();
                                $usesArgon2id = $httpBasicAuthHashAlgorithm === HttpBasicAuthHashAlgorithm::ARGON2ID->value;
                            @endphp
                            <div class="mt-5 border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                                <h3 class="mb-3 text-sm font-semibold text-black dark:text-fg">Password hashing</h3>
                                <div class="grid w-full gap-4 {{ $usesArgon2id ? 'sm:grid-cols-3' : 'sm:grid-cols-2' }}">
                                    <x-forms.listbox id="httpBasicAuthHashAlgorithm" label="Algorithm" onChange="saveBasicAuth"
                                        helper="Algorithm that hashes the password for the proxy labels.<br><br>Traefik supports only bcrypt. Argon2id needs the Caddy proxy, version 2.11 or newer. With Argon2id, labels generated for Traefik use bcrypt."
                                        :options="[
                                            ['value' => HttpBasicAuthHashAlgorithm::BCRYPT->value, 'label' => 'bcrypt', 'description' => 'Works with every proxy'],
                                            ['value' => HttpBasicAuthHashAlgorithm::ARGON2ID->value, 'label' => 'Argon2id', 'disabled' => ! $supportsArgon2id, 'description' => match (true) {
                                                $supportsArgon2id => 'Memory-hard, more resistant to cracking',
                                                $server->proxyType() === ProxyTypes::CADDY->value => 'Needs Caddy 2.11 or newer on this server',
                                                default => 'Only supported by the Caddy proxy',
                                            }],
                                        ]" :disabled="! $canUpdate" />
                                    @if ($usesArgon2id)
                                        <div wire:key="http-basic-auth-argon2id-memory-cost" class="min-w-0">
                                            <x-forms.listbox id="httpBasicAuthArgon2idMemoryCost" label="Memory" onChange="saveBasicAuth"
                                                helper="Memory that the proxy needs to check a password. More memory makes the hash harder to crack, but every login attempt that the proxy has not seen before uses this much memory on the server."
                                                :options="collect([8, 16, 32, 64, 128, 256])->map(fn (int $mebibytes) => ['value' => $mebibytes * 1024, 'label' => $mebibytes.' MiB'])->all()" :disabled="! $canUpdate" />
                                        </div>
                                        <div wire:key="http-basic-auth-argon2id-time-cost" class="min-w-0">
                                            <x-forms.listbox id="httpBasicAuthArgon2idTimeCost" label="Iterations" onChange="saveBasicAuth"
                                                helper="Number of passes over the memory. More iterations make the hash harder to crack and a password check slower."
                                                :options="collect(range(1, 12))->map(fn (int $iterations) => ['value' => $iterations, 'label' => (string) $iterations])->all()" :disabled="! $canUpdate" />
                                        </div>
                                    @else
                                        <div wire:key="http-basic-auth-bcrypt-cost" class="min-w-0">
                                            <x-forms.listbox id="httpBasicAuthBcryptCost" label="Cost factor" onChange="saveBasicAuth"
                                                helper="Each step doubles the work to check or crack the password. Traefik checks the password on every request, so a higher cost makes every request slower."
                                                :options="collect(range(4, 14))->map(fn (int $cost) => ['value' => $cost, 'label' => (string) $cost])->all()" :disabled="! $canUpdate" />
                                        </div>
                                    @endif
                                </div>
                            </div>
                        @endif
                    </div>
                    <form wire:submit="saveIpAllowlist" class="w-full border-t border-neutral-200 pt-5 dark:border-white/[0.07]">
                        <x-unsaved-bar action="saveIpAllowlist" targets="ipAllowlist" />
                        <x-forms.textarea id="ipAllowlist" label="IP allowlist" rows="3" monospace
                            :placeholder="'203.0.113.0/24'.PHP_EOL.'2001:db8::/32'"
                            helper="Only these IP addresses or CIDR ranges (IPv4 or IPv6, one on each line) can reach the application. Other clients get HTTP 403. Leave empty to allow everyone.<br><br>The proxy checks the IP that connects to it. If a CDN or another proxy (for example Cloudflare) is in front of Coolify, restrict access there instead."
                            canGate="update" :canResource="$application" />
                    </form>
                @endunless

                <div @class([
                    'grid w-full gap-4 sm:grid-cols-2',
                    'border-t border-neutral-200 pt-5 dark:border-white/[0.07]' => ! $isCompose,
                ])>
                    <x-forms.listbox id="isGzipEnabled" label="Compression" onChange="saveProxyOptions"
                        helper="The proxy compresses responses with gzip when the client accepts it. Some applications compress responses already. Then you do not need this."
                        :options="[
                            ['value' => true, 'label' => 'Enabled'],
                            ['value' => false, 'label' => 'Disabled'],
                        ]" :disabled="! $canUpdate" />
                    <x-forms.listbox id="isStripprefixEnabled" label="Path prefixes" onChange="saveProxyOptions"
                        helper="For a domain with a path, like /api, the proxy removes the path before the request reaches the application."
                        :options="[
                            ['value' => true, 'label' => 'Strip prefixes'],
                            ['value' => false, 'label' => 'Keep paths as-is'],
                        ]" :disabled="! $canUpdate" />
                    @if ($isTraefikProxy)
                        <x-forms.listbox id="certificateResolverMode" label="Certificate resolver"
                            onChange="saveCertificateResolverMode"
                            helper="Traefik certificate resolver for the HTTPS routes of this application. Choose <span class='font-bold'>None</span> for domains that use certificates from the dynamic configuration of Traefik (for example Cloudflare Origin CA certificates). Redeploy the application to apply the change."
                            :options="[
                                ['value' => 'server', 'label' => 'Server setting ('.$serverCertificateResolver.')'],
                                ['value' => 'none', 'label' => 'None (use your own certificates)'],
                                ['value' => 'custom', 'label' => 'Custom resolver'],
                            ]" :disabled="! $canUpdate" />
                        @if ($certificateResolverMode === 'custom')
                            <form wire:submit="saveCertificateResolver" class="w-full">
                                <x-unsaved-bar action="saveCertificateResolver" targets="certificateResolverName" />
                                <x-forms.input id="certificateResolverName" label="Resolver name" placeholder="cloudflare"
                                    required
                                    helper="Name of a certificate resolver in your Traefik configuration. Letters, numbers, hyphens, and underscores only."
                                    canGate="update" :canResource="$application" />
                            </form>
                        @endif
                    @endif
                </div>
            </div>
        @endif
    </x-application.settings-section>
</div>
