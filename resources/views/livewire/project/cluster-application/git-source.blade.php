<div class="application-settings-form flex flex-col gap-6">
    @if ($ownsSource)
        <form wire:submit="submit" class="flex flex-col gap-6">
            @can('update', $workload)
                <x-unsaved-bar action="submit" targets="gitRepository,gitBranch,gitCommitSha,sourceKind,githubAppId,privateKeyId" />
            @endcan

            <x-application.settings-section id="cluster-application-git-repository" title="Repository"
                description="The Git repository, branch, and commit that a deploy builds on a builder server of the cluster.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <x-forms.input id="gitRepository" label="Repository" required
                        placeholder="https://github.com/coollabsio/coolify-example"
                        canGate="update" :canResource="$workload"
                        helper="An https:// URL for a public repository or a GitHub App, an SSH URL (git@host:owner/repo.git) for a deploy key." />
                    <x-forms.input id="gitBranch" label="Branch" placeholder="main" required
                        canGate="update" :canResource="$workload" />
                    <x-forms.input id="gitCommitSha" label="Commit SHA" placeholder="Latest commit of the branch"
                        canGate="update" :canResource="$workload"
                        helper="A full commit SHA to build on each manual and API deploy. Empty builds the latest commit of the branch. A push webhook always builds its pushed commit." />
                </div>
            </x-application.settings-section>

            <x-application.settings-section id="cluster-application-git-credential" title="Source"
                description="How the builder reads the repository. Saving reads the branch with this source first.">
                <div class="grid gap-4 lg:grid-cols-2">
                    <x-forms.listbox id="sourceKind" label="Source" required canGate="update" :canResource="$workload"
                        :options="[
                            ['value' => 'public', 'label' => 'Public repository', 'description' => 'No credential'],
                            ['value' => 'github-app', 'label' => 'GitHub App', 'description' => 'A one-hour installation token for each build'],
                            ['value' => 'deploy-key', 'label' => 'Deploy key', 'description' => 'A private key of the team, over SSH'],
                        ]" />
                    <div x-cloak x-show="$wire.sourceKind === 'github-app'">
                        <x-forms.listbox id="githubAppId" label="GitHub App" canGate="update" :canResource="$workload"
                            :options="$githubAppOptions" emptyText="No GitHub App with an installation. Add one in Sources." />
                    </div>
                    <div x-cloak x-show="$wire.sourceKind === 'deploy-key'">
                        <x-forms.listbox id="privateKeyId" label="Deploy key" canGate="update" :canResource="$workload"
                            :options="$privateKeyOptions" emptyText="No private key. Add one in Keys & Tokens." />
                    </div>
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
