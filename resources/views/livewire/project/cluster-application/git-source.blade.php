<div class="application-settings-form flex flex-col gap-6">
    @if ($ownsSource)
        <form wire:submit="submit" class="flex flex-col gap-6">
            @can('update', $workload)
                <x-unsaved-bar action="submit" targets="gitRepository,gitBranch,gitCommitSha,sourceKind,githubAppId,gitlabAppId,giteaAppId,privateKeyId" />
            @endcan

            <x-application.settings-section id="cluster-application-git-repository" title="Repository"
                description="The Git repository, branch, and commit that a deploy builds on a builder server of the cluster.">
                @if ($workload->gitBranchUrl() || $workload->gitCommitsUrl())
                    <x-slot:actions>
                        <div class="flex flex-wrap items-center gap-2">
                            @if ($workload->gitBranchUrl())
                                <a target="_blank" rel="noopener noreferrer" class="button" href="{{ $workload->gitBranchUrl() }}">
                                    Repository
                                    <x-external-link />
                                </a>
                            @endif
                            @if ($workload->gitCommitsUrl())
                                <a target="_blank" rel="noopener noreferrer" class="button" href="{{ $workload->gitCommitsUrl() }}">
                                    Commits
                                    <x-external-link />
                                </a>
                            @endif
                        </div>
                    </x-slot:actions>
                @endif
                <div class="grid gap-4 lg:grid-cols-2">
                    <x-forms.input id="gitRepository" label="Repository" required
                        placeholder="https://github.com/coollabsio/coolify-example"
                        canGate="update" :canResource="$workload"
                        helper="An https:// URL for a public repository or an App source (on the host of the source), an SSH URL (git@host:owner/repo.git) for a deploy key. A new repository removes the previews of the old one." />
                    <x-forms.input id="gitBranch" label="Branch" placeholder="main" required
                        canGate="update" :canResource="$workload" />
                    <x-forms.input id="gitCommitSha" label="Commit SHA" placeholder="Latest commit of the branch"
                        canGate="update" :canResource="$workload"
                        helper="A full commit SHA to build on each manual and API deploy. Empty builds the latest commit of the branch. A push webhook always builds its pushed commit." />
                </div>
            </x-application.settings-section>

            <x-application.settings-section id="cluster-application-git-credential" title="Source"
                description="How the builder reads the repository. Saving reads the branch with this source first. Cluster builds need an https:// source URL, so sources with an http:// URL are not listed.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <x-forms.listbox id="sourceKind" label="Source" required canGate="update" :canResource="$workload"
                        :options="[
                            ['value' => 'public', 'label' => 'Public repository', 'description' => 'No credential'],
                            ...array_map(fn ($kind) => ['value' => $kind->value, 'label' => ucfirst($kind->label()), 'description' => $kind->description()], \App\Enums\NodeGitSourceKind::cases()),
                        ]" />
                    @foreach (\App\Enums\NodeGitSourceKind::cases() as $kind)
                        <div x-cloak x-show="$wire.sourceKind === '{{ $kind->value }}'" wire:key="git-source-{{ $kind->value }}">
                            <x-forms.listbox :id="$sourceIdProperties[$kind->value]" :label="ucfirst($kind->label())" canGate="update" :canResource="$workload"
                                :options="$sourceOptions[$kind->value]"
                                :emptyText="$kind === \App\Enums\NodeGitSourceKind::DEPLOY_KEY ? 'No private key. Add one in Keys & Tokens.' : 'No connected '.$kind->label().'. Add one in Sources.'" />
                        </div>
                    @endforeach
                </div>
            </x-application.settings-section>
        </form>
    @else
        <x-application.settings-section id="cluster-application-git-repository" title="Repository"
            description="{{ $workload->isPreview() ? 'A preview builds the pull request of its application, with the source of its application.' : 'A service of a stack builds from the Git source of its stack.' }}">
            <div class="grid gap-4 lg:grid-cols-2">
                <x-forms.copy-input label="Repository" :text="$workload->git_repository" />
                <x-forms.copy-input label="{{ $workload->isPreview() ? 'Pull request ref' : 'Branch' }}"
                    :text="$workload->isPreview() && filled($workload->pull_request_ref) ? $workload->pull_request_ref : $workload->git_branch" />
            </div>
        </x-application.settings-section>
    @endif
</div>
