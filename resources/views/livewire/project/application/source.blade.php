<div class="application-settings-form flex flex-col gap-6">
    <form wire:submit="submit" class="flex flex-col gap-6">
        <x-unsaved-bar action="submit" />

        <x-application.settings-section title="Repository"
            description="Configure the Git repository, branch, and commit Coolify deploys.">
            <x-slot:actions>
                <div class="flex flex-wrap items-center gap-2">
                    @if (filled($application?->gitBranchLocation))
                        <a target="_blank" class="button" href="{{ $application->gitBranchLocation }}">
                            Repository
                            <x-external-link />
                        </a>
                    @endif
                    @if (data_get($application, 'source.is_public') === false && $application->source instanceof \App\Models\GithubApp)
                        <a target="_blank" class="button" href="{{ getInstallationPath($application->source) }}">
                            Git app
                            <x-external-link />
                        </a>
                    @endif
                    @if (filled($application?->gitCommits))
                        <a target="_blank" class="button" href="{{ $application->gitCommits }}">
                            Commits
                            <x-external-link />
                        </a>
                    @endif
                </div>
            </x-slot:actions>

            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.input placeholder="coollabsio/coolify-example" id="gitRepository" label="Repository" required
                    helper="An https:// URL or an owner/repository path for a public repository or a Git App source, or an SSH URL (git@host:owner/repo.git) for a deploy key."
                    canGate="update" :canResource="$application" />
                <x-forms.input placeholder="main" id="gitBranch" label="Branch" required canGate="update"
                    :canResource="$application" />
                <x-forms.input placeholder="HEAD" id="gitCommitSha" label="Commit SHA" canGate="update"
                    helper="A full commit SHA to build on each manual and API deploy. HEAD or empty builds the latest commit of the branch. A push webhook always builds its pushed commit."
                    :canResource="$application" />
            </div>
        </x-application.settings-section>

        @php
            $usesGitSsh = $application->gitSshHost() !== null;
        @endphp
        @if ($usesGitSsh || filled($application->git_ssh_known_hosts))
        <x-application.settings-section id="ssh-host-keys" title="SSH host keys" x-data="{ editManually: false }" x-on:known-hosts-invalid.window="editManually = true" flush
            description="The host keys that git over SSH accepts for self-hosted Git hosts. On the first deployment, Coolify saves the key that the host sends, and later deployments fail if the key changes. To accept a new key (also of a submodule host), click Fetch current host key, compare the fingerprint with the fingerprint from the administrator of the Git host, and click Accept. GitHub, GitLab.com, and Bitbucket Cloud always accept their published keys. If GitHub or Bitbucket Cloud changes its keys, click Fetch current host key to read the new keys from their official HTTPS endpoint. If GitLab.com changes its keys, click Fetch current host key and compare the fingerprint with the keys on docs.gitlab.com.">
            @can('update', $application)
                <x-slot:actions>
                    <button type="button" class="button" @click="editManually = !editManually" :aria-expanded="editManually" aria-controls="manual-host-keys">
                        <x-reicon name="edit" class="size-3.5" />
                        Edit manually
                    </button>
                    @if ($usesGitSsh || filled($application->git_ssh_known_hosts))
                        <x-forms.button type="button" wire:click="fetchHostKeys" wire:loading.attr="disabled"
                            wire:target="fetchHostKeys">
                            Fetch current host key
                        </x-forms.button>
                    @endif
                </x-slot:actions>
            @endcan
            @if ($fetchedHostKeys !== [])
                <x-callout type="warning" title="Compare these fingerprints before you accept them" class="mb-4">
                    <p>These are the keys that the Git host sends now. Accept them only if the fingerprint is the same
                        as the fingerprint from the administrator of the Git host.</p>
                    <ul class="my-2 flex flex-col gap-1">
                        @foreach ($this->fetchedHostKeyFingerprints() as $fingerprint)
                            <li class="break-all"><span class="font-medium">{{ $fingerprint['host'] }}</span>
                                {{ $fingerprint['type'] }} <span class="font-mono">{{ $fingerprint['fingerprint'] }}</span></li>
                        @endforeach
                    </ul>
                    <div class="flex flex-wrap gap-2">
                        <x-forms.button type="button" wire:click="acceptFetchedHostKeys">Accept</x-forms.button>
                        <x-forms.button type="button" wire:click="declineFetchedHostKeys">Decline</x-forms.button>
                    </div>
                </x-callout>
            @endif
            @php
                $fingerprints = [...$this->publishedHostKeyFingerprints(), ...$this->knownHostFingerprints()];
            @endphp
            @if ($fingerprints === [])
                <x-empty size="sm" icon-name="keys" title="No saved host keys"
                    description="The next deployment saves the key that the Git host sends. To save it now, click Fetch current host key." />
            @else
                <div class="data-table">
                    <div class="min-w-[36rem]">
                    <div class="grid grid-cols-[minmax(0,1fr)_7rem_minmax(0,2fr)_1.75rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                        <span class="pl-11">Host</span><span>Type</span><span>Fingerprint</span><span></span>
                    </div>
                    <ul class="divide-y divide-neutral-200 dark:divide-white/[0.07]">
                    @foreach ($fingerprints as $fingerprint)
                        <li wire:key="host-key-{{ $fingerprint['id'] }}"
                            class="grid min-h-14 grid-cols-[minmax(0,1fr)_7rem_minmax(0,2fr)_1.75rem] items-center gap-3 px-4 py-2.5 transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]">
                            <div class="flex min-w-0 items-center gap-3">
                                <div class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim"><x-reicon name="keys" class="size-4" /></div>
                                <div class="min-w-0">
                                    <span class="break-all text-[13px] font-semibold text-black dark:text-fg">{{ $fingerprint['host'] }}</span>
                                    @if ($fingerprint['published'])
                                        <p class="text-[12px] text-neutral-500 dark:text-fg-dim">Published by the provider, used for every deployment</p>
                                    @endif
                                </div>
                            </div>
                            <span class="text-[12px] text-neutral-500 dark:text-fg-dim">{{ $fingerprint['type'] }}</span>
                            <span class="break-all font-mono text-[12px] text-neutral-500 dark:text-fg-dim">{{ $fingerprint['fingerprint'] }}</span>
                            @if ($fingerprint['published'])
                                <span></span>
                            @else
                            @can('update', $application)
                            <x-modal-confirmation class="!w-auto shrink-0" title="Remove host key?" buttonTitle="Remove"
                                isErrorButton canGate="update" :canResource="$application"
                                submitAction="removeHostKey('{{ $fingerprint['id'] }}')" :actions="[
                                    'The host key ' . $fingerprint['fingerprint'] . ' of ' . $fingerprint['host'] . ' will be removed.',
                                    'The next deployment saves the key that the Git host sends then, without a check.',
                                ]" :confirmWithPassword="false" :confirmWithText="false" step2ButtonText="Remove host key">
                                <x-slot:trigger>
                                    <button type="button"
                                        class="icon-button shrink-0 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                        title="Remove host key" aria-label="Remove host key of {{ $fingerprint['host'] }}">
                                        <x-reicon name="trash" class="size-3.5" />
                                    </button>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                            @endcan
                            @endif
                        </li>
                    @endforeach
                    </ul>
                    </div>
                </div>
            @endif
            @can('update', $application)
                <div id="manual-host-keys" x-show="editManually" x-cloak class="p-4">
                    <div>
                        <x-forms.textarea id="gitSshKnownHosts" rows="4" label="Known hosts"
                            helper="One line for each key: host key-type key. Use [host]:port for a custom SSH port. GitHub and Bitbucket Cloud use their published keys and cannot be added here. Click Save to apply."
                            placeholder="[git.example.com]:2222 ssh-ed25519 AAAA..." canGate="update"
                            :canResource="$application" />
                    </div>
                </div>
            @endcan
        </x-application.settings-section>
        @endif
        @if ($application->deploymentType() === 'other')
            <x-application.settings-section title="HTTPS credentials"
                description="The username and password or access token Coolify uses to clone a private repository from a custom Git host (Azure DevOps, Bitbucket, Gitea, and others) over HTTP(S). Coolify sends them only to the host of the repository URL and never shows the saved password or token.">
                @if ($hasGitHttpsPassword)
                    @can('update', $application)
                        <x-slot:actions>
                            <x-forms.button type="button" isError wire:click="removeGitHttpsCredential">
                                Remove credentials
                            </x-forms.button>
                        </x-slot:actions>
                    @endcan
                @endif
                <div class="grid gap-4 lg:grid-cols-2">
                    <x-forms.input id="gitHttpsUsername" label="Username" autocomplete="off"
                        helper="Some hosts accept any username with an access token (for example Azure DevOps)."
                        canGate="update" :canResource="$application" />
                    <x-forms.input id="gitHttpsPassword" type="password" label="Password or token"
                        autocomplete="new-password"
                        placeholder="{{ $hasGitHttpsPassword ? 'Saved. Enter a new value to replace it.' : '' }}"
                        canGate="update" :canResource="$application" />
                </div>
            </x-application.settings-section>
        @endif
    </form>

    @if (filled($privateKeyId))
        <x-application.settings-section title="Deploy key"
            description="The SSH key Coolify uses to clone this private repository. A new key applies at once.">
            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.listbox htmlId="deployKey" label="Private key" required :wire="false" :value="$privateKeyId"
                    onChange="setPrivateKey" :onChangeArgs="[]" canGate="update" :canResource="$application"
                    :options="[
                        ['value' => $privateKeyId, 'label' => $privateKeyName],
                        ...$privateKeys->map(fn ($key) => ['value' => $key->id, 'label' => $key->name])->values()->all(),
                    ]" />
            </div>
        </x-application.settings-section>
    @else
        @php
            $sourceSubtitle = fn ($source) => match ($source?->getMorphClass()) {
                \App\Models\GithubApp::class => filled($source->accountName()) ? 'GitHub · '.$source->accountName() : (data_get($source, 'is_public') ? 'Public GitHub' : 'GitHub · Personal account'),
                \App\Models\GitlabApp::class => filled(data_get($source, 'group_name')) ? 'GitLab · '.$source->group_name : 'GitLab · Personal account',
                \App\Models\GiteaApp::class => filled(data_get($source, 'organization')) ? 'Gitea · '.$source->organization : 'Gitea · Personal account',
                default => 'Git source',
            };
            $sourceOption = fn ($source) => ['value' => $source->id.':'.$source->getMorphClass(), 'label' => $source->name, 'description' => $sourceSubtitle($source)];
            $currentSource = $application->source;
        @endphp
        <x-application.settings-section title="Source"
            description="The Git provider App Coolify uses to clone this repository. A new source applies at once. Add more sources in Sources.">
            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.listbox htmlId="gitSource" label="Source" required :wire="false"
                    :value="$currentSource ? $currentSource->id.':'.$currentSource->getMorphClass() : null"
                    onChange="selectSource" :onChangeArgs="[]" canGate="update" :canResource="$application"
                    emptyText="No connected source. Add one in Sources."
                    :options="[
                        ...($currentSource ? [$sourceOption($currentSource)] : []),
                        ...$sources->map($sourceOption)->values()->all(),
                    ]" />
            </div>
        </x-application.settings-section>
    @endif
</div>
