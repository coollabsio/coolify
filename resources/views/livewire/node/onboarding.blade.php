<div class="application-settings-form w-full">
    <x-slot:title>Add cluster server | Coolify</x-slot>

    <header class="mb-5">
        <x-back-link :href="route('server.index')">Servers</x-back-link>
        <h1 class="text-[24px]! leading-7! font-semibold! tracking-tight!">Add cluster server</h1>
        <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Connect a server. Coolify installs and configures the required components.</p>
    </header>

    <ol class="mb-6 grid grid-cols-3 overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
        @foreach ([1 => 'Connect', 2 => 'Install', 3 => 'Ready'] as $number => $label)
            <li class="flex items-center gap-2 border-r border-neutral-200 px-3 py-3 last:border-r-0 dark:border-white/[0.08] {{ $step >= $number ? 'text-black dark:text-fg' : 'text-neutral-400 dark:text-fg-faint' }}">
                <span class="flex size-6 shrink-0 items-center justify-center rounded-full text-[11px] font-semibold {{ $step >= $number ? 'bg-coollabs text-white' : 'bg-neutral-100 dark:bg-white/[0.06]' }}">{{ $number }}</span>
                <span class="text-[12px] font-semibold">{{ $label }}</span>
            </li>
        @endforeach
    </ol>

    @if ($step === 1)
        <form wire:submit="connect">
            <x-application.settings-section title="Connect your server"
                helper="Use a fresh Linux server that Coolify can reach through SSH.">
                <x-slot:actions><x-forms.button type="submit" isHighlighted wire:loading.attr="disabled"><span wire:loading.remove wire:target="connect">Connect</span><span wire:loading wire:target="connect">Checking connection...</span></x-forms.button></x-slot:actions>
                <div class="grid gap-4 sm:grid-cols-2">
                    <x-forms.input wire:model="ip" label="IP address" placeholder="203.0.113.10" required />
                    <x-forms.input wire:model="name" label="Server name" required />
                    <div class="sm:col-span-2">
                        <x-forms.listbox id="privateKeyId" label="SSH private key" required placeholder="Select a private key"
                            :options="$privateKeys->map(fn ($privateKey) => ['value' => $privateKey->id, 'label' => $privateKey->name])->values()->all()" />
                        @if ($privateKeys->isEmpty())<a href="{{ route('security.private-key.index') }}" {{ wireNavigate() }} class="mt-2 inline-block text-[12px]">Add an SSH private key</a>@endif
                    </div>
                </div>
                <details class="group/advanced mt-4 rounded-lg border border-neutral-200 dark:border-white/[0.08]">
                    <summary class="flex cursor-pointer list-none items-center gap-1.5 rounded-lg px-3 py-2.5 text-[12px] font-medium text-neutral-600 hover:text-neutral-950 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-coollabs dark:text-fg-dim dark:hover:text-fg dark:focus-visible:outline-brand [&::-webkit-details-marker]:hidden"><x-reicon name="chevron-down" class="size-3.5 shrink-0 -rotate-90 transition-transform group-open/advanced:rotate-0" />Advanced connection settings</summary>
                    <div class="grid gap-4 border-t border-neutral-200 p-3 dark:border-white/[0.08] sm:grid-cols-2">
                        <x-forms.input wire:model="user" label="SSH user" required />
                        <x-forms.input wire:model="port" type="number" label="SSH port" required />
                        <div class="sm:col-span-2"><x-forms.input wire:model="coolifyUrl" label="Coolify callback URL" helper="The server uses this URL to connect to Coolify." required /></div>
                    </div>
                </details>
                @if ($errors->any())
                    <div role="alert" class="mt-3 rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-[12px] text-red-700 dark:text-red-300">{{ $errors->first() }}</div>
                @endif
            </x-application.settings-section>
        </form>
    @elseif ($step === 2)
        <form wire:submit="install">
            <x-application.settings-section title="Server connected"
                helper="Review the cluster. Coolify will install missing components.">
                <x-slot:badges><x-status-badge status="Connected" type="success" /></x-slot:badges>
                <x-slot:actions><x-forms.button type="submit" isHighlighted wire:loading.attr="disabled"><span wire:loading.remove wire:target="install">Install server</span><span wire:loading wire:target="install">Starting...</span></x-forms.button></x-slot:actions>
                @if ($clusters->isNotEmpty())
                    <div class="grid gap-3 sm:grid-cols-2" role="radiogroup" aria-label="Cluster">
                        @foreach (['existing' => ['Existing cluster', 'Add this server to a cluster.'], 'new' => ['New cluster', 'Create a private cluster.']] as $modeValue => [$modeTitle, $modeDescription])
                            <label wire:key="cluster-mode-{{ $modeValue }}"
                                class="flex cursor-pointer items-start gap-2.5 rounded-lg border border-neutral-200 bg-white p-3 text-[12px] transition-colors hover:bg-neutral-50 has-[:checked]:border-coollabs/40 has-[:checked]:bg-coollabs/[0.06] dark:border-white/[0.08] dark:bg-white/[0.03] dark:hover:bg-white/[0.05] dark:has-[:checked]:border-warning/40 dark:has-[:checked]:bg-warning/[0.07]">
                                <input type="radio" wire:model.live="clusterMode" value="{{ $modeValue }}"
                                    class="mt-0.5 size-4 shrink-0 border-neutral-300 text-coollabs focus:ring-coollabs dark:border-white/20 dark:bg-transparent dark:text-warning dark:focus:ring-warning">
                                <span class="min-w-0">
                                    <strong class="block text-[13px] font-semibold text-black dark:text-fg">{{ $modeTitle }}</strong>
                                    <span class="text-neutral-500 dark:text-fg-dim">{{ $modeDescription }}</span>
                                </span>
                            </label>
                        @endforeach
                    </div>
                @endif
                <div class="mt-4">
                    @if ($clusterMode === 'existing' && $clusters->isNotEmpty())
                        <x-forms.listbox id="clusterUuid" label="Cluster" required placeholder="Select a cluster"
                            :options="$clusters->map(fn ($cluster) => ['value' => $cluster->uuid, 'label' => $cluster->name])->values()->all()" />
                    @else
                        <x-forms.input wire:model="clusterName" label="Cluster name" required />
                    @endif
                </div>
                <details class="group/technical mt-4 rounded-lg border border-neutral-200 dark:border-white/[0.08]"><summary class="flex cursor-pointer list-none items-center gap-1.5 rounded-lg px-3 py-2.5 text-[12px] font-medium text-neutral-600 hover:text-neutral-950 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-coollabs dark:text-fg-dim dark:hover:text-fg dark:focus-visible:outline-brand [&::-webkit-details-marker]:hidden"><x-reicon name="chevron-down" class="size-3.5 shrink-0 -rotate-90 transition-transform group-open/technical:rotate-0" />Technical details</summary><dl class="grid grid-cols-2 gap-3 border-t border-neutral-200 p-3 text-[12px] dark:border-white/[0.08] sm:grid-cols-3">@foreach (['hostname' => 'Hostname', 'os' => 'Operating system', 'arch' => 'Architecture', 'cpus' => 'CPU cores', 'package_manager' => 'Package manager'] as $key => $label)<div><dt class="text-neutral-500 dark:text-fg-faint">{{ $label }}</dt><dd class="mt-0.5 font-medium">{{ data_get($inspection, $key, 'Unknown') }}</dd></div>@endforeach<div><dt class="text-neutral-500 dark:text-fg-faint">Podman</dt><dd class="mt-0.5 font-medium">{{ data_get($inspection, 'podman_installed') ? 'Installed' : 'Will be installed' }}</dd></div></dl></details>
            </x-application.settings-section>
        </form>
    @else
        @php
            $currentStep = data_get($onboarding, 'step', 'queued'); $status = data_get($onboarding, 'status', 'queued');
            if ($status === 'queued' || $currentStep === 'queued') {
                $currentStep = 'preparing';
            }
            $steps = ['preparing' => ['Preparing server', 'Checking the host and packages'], 'installing' => ['Installing server components', 'Installing Podman and Sentinel'], 'connecting' => ['Connecting to Coolify', 'Starting the secure control channel'], 'networking' => ['Configuring network', 'Joining the private cluster mesh'], 'verifying' => ['Running final checks', 'Checking the server connection']];
            $keys = array_keys($steps); $currentIndex = array_search($currentStep, $keys, true); $currentIndex = $currentIndex === false ? -1 : $currentIndex;
        @endphp
        <div @if (!in_array($status, ['ready', 'failed'])) wire:poll.2s="refreshStatus" @endif>
            <x-application.settings-section :title="$status === 'ready' ? 'Your server is ready' : ($status === 'failed' ? 'Installation needs attention' : 'Installing your server')">
                @if ($status === 'failed')
                    <x-slot:actions><x-forms.button wire:click="retry" isHighlighted wire:loading.attr="disabled">Retry installation</x-forms.button></x-slot:actions>
                @elseif ($status === 'ready')
                    <x-slot:actions><a href="{{ route('node.show', ['node_uuid' => $node?->uuid]) }}" {{ wireNavigate() }} class="button">View server</a><a href="{{ route('project.index') }}" {{ wireNavigate() }} class="button button-highlighted">Deploy an application</a></x-slot:actions>
                @endif
                <p class="mb-4 text-[13px] text-neutral-500 dark:text-fg-dim">{{ $status === 'ready' ? $node?->name.' is connected to '.$node?->cluster?->name.'.' : ($status === 'failed' ? 'Installation stopped at the highlighted step. Review the details and retry.' : 'You can leave this page. Installation continues in the background.') }}</p>
                <div class="divide-y divide-neutral-200 overflow-hidden rounded-lg border border-neutral-200 dark:divide-white/[0.08] dark:border-white/[0.08]">
                    @foreach ($steps as $key => [$title, $description])
                        @php $index = array_search($key, $keys, true); $itemStatus = $status === 'ready' || $index < $currentIndex ? 'success' : ($status === 'failed' && $key === $currentStep ? 'error' : ($key === $currentStep ? 'running' : 'pending')); @endphp
                        <x-checkpoint-item :title="$title" :description="$description" :status="$itemStatus" />
                    @endforeach
                </div>
                @if ($status === 'failed')
                    <div class="mt-4 rounded-lg border border-red-500/20 bg-red-500/10 p-3 text-[12px] text-red-700 dark:text-red-300">{{ data_get($onboarding, 'error') }}</div>
                    <details class="group/technical mt-3 rounded-lg border border-neutral-200 dark:border-white/[0.08]">
                        <summary class="flex cursor-pointer list-none items-center gap-1.5 rounded-lg px-3 py-2.5 text-[12px] font-medium text-neutral-600 hover:text-neutral-950 focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-coollabs dark:text-fg-dim dark:hover:text-fg dark:focus-visible:outline-brand [&::-webkit-details-marker]:hidden"><x-reicon name="chevron-down" class="size-3.5 shrink-0 -rotate-90 transition-transform group-open/technical:rotate-0" />Technical details</summary>
                        <div class="border-t border-neutral-200 p-3 dark:border-white/[0.08]">
                            <dl class="grid grid-cols-1 gap-3 text-[12px] sm:grid-cols-2">
                                <div><dt class="text-neutral-500 dark:text-fg-faint">Failed step</dt><dd class="mt-0.5 font-medium">{{ data_get($steps, $currentStep.'.0', str($currentStep)->replace('_', ' ')->title()) }}</dd></div>
                                <div><dt class="text-neutral-500 dark:text-fg-faint">Server</dt><dd class="mt-0.5 break-all font-medium">{{ $node?->name }} ({{ $node?->ip }})</dd></div>
                                <div><dt class="text-neutral-500 dark:text-fg-faint">Operating system</dt><dd class="mt-0.5 font-medium">{{ data_get($node?->metadata, 'os', 'Unknown') }}</dd></div>
                                <div><dt class="text-neutral-500 dark:text-fg-faint">Last update</dt><dd class="mt-0.5 font-medium">{{ data_get($onboarding, 'updated_at', 'Unknown') }}</dd></div>
                            </dl>
                            <div class="mt-3">
                                <p class="mb-1.5 text-[11px] font-medium text-neutral-500 dark:text-fg-faint">Error output</p>
                                <pre class="max-h-64 overflow-auto whitespace-pre-wrap break-words rounded-md bg-neutral-100 p-3 font-mono text-[11px] leading-5 text-neutral-800 select-text dark:bg-black/30 dark:text-fg-dim">{{ data_get($onboarding, 'technical_error', 'No technical error output was recorded.') }}</pre>
                            </div>
                        </div>
                    </details>
                @endif
            </x-application.settings-section>
            @if ($needsImageStorageChoice)
                <form wire:submit="saveImageStorage" class="mt-6">
                    <x-application.settings-section title="Where the cluster stores images"
                        helper="{{ $node->cluster->name }} has more than one server now. By default, builds stay on the servers, and each server copies an image from the server that has it.">
                        <x-slot:badges><x-status-badge status="New option" type="neutral" /></x-slot:badges>
                        <x-slot:actions>
                            <a href="{{ route('node-cluster.advanced', ['cluster_uuid' => $node->cluster->uuid]) }}#node-cluster-image-storage-section" {{ wireNavigate() }} class="button">Choose later</a>
                            <x-forms.button type="submit" isHighlighted wire:target="saveImageStorage">Save</x-forms.button>
                        </x-slot:actions>
                        <div class="flex flex-col gap-4">
                            <x-forms.listbox id="imageStorage" label="Storage" required
                                :options="[
                                    ['value' => 'local', 'label' => 'On the servers (recommended)', 'description' => 'No setup. Each server copies an image from the server that has it, and only the missing layers move. An image is not available while the only server that has it is offline.'],
                                    ['value' => 'external', 'label' => 'External registry', 'description' => 'A registry of your team, for example GHCR, Docker Hub, or Harbor. It stays available when a server is offline.'],
                                ]" />
                            <div x-cloak x-show="$wire.imageStorage === 'external'" class="grid gap-4 lg:grid-cols-2">
                                <x-forms.input id="imageRepository" label="Repository" placeholder="ghcr.io/your-org/coolify-builds"
                                    helper="One repository for every application of the cluster. Each build gets the tag &lt;application&gt;-&lt;build&gt;." />
                                <x-forms.listbox id="imageRegistryCredentialUuid" label="Registry credential" :options="$registryCredentialOptions"
                                    helper="The login that pushes and pulls. It needs write access to the repository. Add one in Keys & Tokens, Registry Credentials." />
                            </div>
                            <p class="text-[12px] text-neutral-500 dark:text-fg-dim">With an external registry, deploy each Git application again, so that its image is in the registry.</p>
                        </div>
                    </x-application.settings-section>
                </form>
            @endif
        </div>
    @endif
</div>
