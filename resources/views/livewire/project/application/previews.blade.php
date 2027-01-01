<div class="flex flex-col gap-6">
    @if ($application->git_based() || $application->build_pack === 'dockerimage')
        @php
            $canUpdate = auth()->user()->can('update', $application);
        @endphp
        <x-application.settings-section id="preview-settings-section" title="Preview settings"
            helper="{{ $application->git_based() ? 'Automatic pull request deployments, who can trigger them, and preview variables.' : 'Values of new preview variables.' }}">
            @if ($application->git_based())
            <x-slot:actions>
                @can('update', $application)
                    @if ($application->isGithubAppSource())
                        <x-modal-input title="Pull requests"
                            subtitle="Load open pull requests from GitHub, then configure or deploy a preview."
                            :wireIgnore="false" :isLarge="true">
                            <x-slot:content>
                                <x-forms.button wire:click="load_prs">
                                    Load pull requests
                                </x-forms.button>
                            </x-slot:content>
                            <x-slot:headerActions>
                                @isset($rate_limit_remaining)
                                    <span class="text-xs text-neutral-500 dark:text-fg-dim">
                                        {{ $rate_limit_remaining }} requests remaining
                                    </span>
                                @endisset
                                <x-forms.button wire:click="load_prs">
                                    Refresh
                                </x-forms.button>
                            </x-slot:headerActions>

                            <div class="-m-4" wire:loading.block wire:target="load_prs">
                                <x-skeleton.list :rows="3" :buttons="2" label="Loading pull requests" />
                            </div>

                            <div class="-m-4" wire:loading.remove wire:target="load_prs">
                                @forelse ($pull_requests as $pull_request)
                                    <div
                                        class="flex flex-col gap-3 border-b border-neutral-200 px-4 py-3.5 last:border-b-0 sm:flex-row sm:items-center dark:border-white/[0.07]">
                                        <div
                                            class="flex h-9 min-w-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 px-1 font-mono text-xs font-semibold text-neutral-600 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                                            #{{ data_get($pull_request, 'number') }}
                                        </div>
                                        <div class="min-w-0 flex-1">
                                            <h4 class="truncate text-sm font-semibold text-black dark:text-fg">
                                                {{ data_get($pull_request, 'title') }}
                                            </h4>
                                            @if (str(data_get($pull_request, 'html_url'))->startsWith(['https://', 'http://']))
                                                <a target="_blank"
                                                    class="mt-1 inline-flex items-center gap-1 text-xs text-neutral-500 hover:text-coollabs dark:text-fg-dim dark:hover:text-brand-light"
                                                    href="{{ data_get($pull_request, 'html_url') }}">
                                                    Open on GitHub
                                                    <x-external-link />
                                                </a>
                                            @endif
                                        </div>
                                        <div class="flex shrink-0 items-center gap-2">
                                            <x-forms.button
                                                wire:click="add({{ (int) data_get($pull_request, 'number') }}, {{ Js::from(data_get($pull_request, 'html_url')) }})">
                                                Configure
                                            </x-forms.button>
                                            @can('deploy', $application)
                                                <x-forms.button
                                                    wire:click="add_and_deploy({{ (int) data_get($pull_request, 'number') }}, {{ Js::from(data_get($pull_request, 'html_url')) }})">
                                                    Deploy preview
                                                </x-forms.button>
                                            @endcan
                                        </div>
                                    </div>
                                @empty
                                    <x-empty size="sm" title="No open pull requests"
                                        description="No open pull requests were found for this repository."
                                        icon-name="sources" />
                                @endforelse
                            </div>
                        </x-modal-input>
                    @endif
                    @if ($isPreviewDeploymentsEnabled)
                        <x-forms.button wire:click="togglePreviewDeployments" wire:target="togglePreviewDeployments">
                            Disable preview deployments
                        </x-forms.button>
                    @else
                        <x-forms.button wire:click="togglePreviewDeployments" wire:target="togglePreviewDeployments"
                            isHighlighted>
                            Enable preview deployments
                        </x-forms.button>
                    @endif
                @endcan
            </x-slot:actions>
            @endif

            <div class="grid w-full gap-4 md:grid-cols-2">
                @if ($application->git_based())
                <x-forms.listbox id="isPrDeploymentsPublicEnabled" label="PR deployment access" onChange="savePreviewSettings"
                    helper="When public, anyone can trigger PR deployments. Otherwise only PRs from branches in the same repository are deployed and fork PRs are blocked. This setting applies only while preview deployments are enabled. When they are disabled, previews that you deploy by hand are deployed as repository members only.<br><br><span class='font-bold'>Docker Compose:</span> with repository members only, a preview of a branch in the same repository deploys the compose file of its PR. Public previews, and previews added by PR number or through the API, deploy the compose file of the base branch.<br><br><span class='font-bold'>Secrets:</span> the code of a fork PR can read all environment variables of its preview. When public, previews do not get preview variables that have the production value (marked 'Production value', after shared variables are resolved), also after the production value changes, and shared variables are resolved only in preview variables, not in the compose file. This is not full isolation: the preview runs on the same server as production. Give previews their own values, and do not use production secrets in them."
                    :options="[
                        ['value' => false, 'label' => 'Repository members only'],
                        ['value' => true, 'label' => 'Public (fork PRs allowed)'],
                    ]" :disabled="! $canUpdate || ! $isPreviewDeploymentsEnabled" />
                @endif
                <x-forms.listbox id="useProductionValuesInPreviews" label="New preview variables" onChange="savePreviewSettings"
                    helper="Coolify adds a preview copy of each new production variable.<br><br><span class='font-bold'>Copy production value:</span> the copy gets the production value.<br><span class='font-bold'>Leave empty:</span> the copy gets only the name, and previews do not get preview variables that have the production value (marked 'Production value'). Use this when untrusted code can run in previews (for example, branches that cannot be merged, or bot PRs), or when production secrets must not reach previews.<br><br>Existing preview values do not change."
                    :options="[
                        ['value' => true, 'label' => 'Copy production value'],
                        ['value' => false, 'label' => 'Leave empty'],
                    ]" :disabled="! $canUpdate" />
            </div>
            @if ($isPrDeploymentsPublicEnabled)
                <div class="w-full">
                    <x-forms.listbox id="isPrDeploymentsPublicApprovalRequired"
                        label="Require approval for fork pull requests" onChange="saveForkApprovalSetting"
                        helper="When on, each new commit of a fork pull request waits until an admin approves it.<br><br><span class='font-bold'>Warning:</span> when off, Coolify deploys every fork commit automatically, and the code of a fork can take control of the server."
                        :options="[
                            ['value' => true, 'label' => 'Required for each commit'],
                            ['value' => false, 'label' => 'Not required (deploy automatically)'],
                        ]" :disabled="! $canUpdate || ! $isPreviewDeploymentsEnabled" />
                </div>
            @endif
        </x-application.settings-section>
    @endif

    <livewire:project.application.preview.form :application="$application" />

    @if (count($application->additional_servers) > 0)
        <x-callout type="info" title="Preview deployment server">
            Preview deployments run on {{ $application->destination->server->name }}.
        </x-callout>
    @endif

    @if ($application->build_pack === 'dockerimage')
        <x-application.settings-section id="manual-preview-section" title="Manual preview"
            helper="Deploy a preview directly from a Docker image tag.">
            <form wire:submit.prevent="addDockerImagePreview"
                class="grid gap-4 md:grid-cols-[minmax(0,1fr)_minmax(0,1fr)_auto] md:items-end">
                <x-forms.input id="manualPullRequestId" label="Preview ID" type="number" min="1"
                    helper="A positive whole number, for example 1234. Used for domains, logs, container names, and cleanup." />
                <x-forms.input id="manualDockerTag" label="Docker tag"
                    helper="For example, pr_1234." />
                @can('deploy', $application)
                    <x-forms.button type="submit">Deploy preview</x-forms.button>
                @endcan
            </form>
        </x-application.settings-section>
    @endif

    <x-application.settings-section id="preview-deployments-section" title="Preview deployments"
        helper="Manage domains, deployments, logs, and lifecycle actions for configured previews." flush>
        @forelse (data_get($application, 'previews') as $preview)
            @php
                $previewStatus = str(data_get($preview, 'status'));
                $previewIsStopped = $previewStatus->startsWith('exited');
            @endphp
            <section class="border-b border-neutral-200 p-4 last:border-b-0 dark:border-white/[0.07]"
                wire:key="preview-container-{{ $preview->pull_request_id }}">
                <div class="flex flex-col gap-3 lg:flex-row lg:items-start lg:justify-between">
                    <div class="flex min-w-0 items-center gap-3">
                        <div
                            class="flex h-9 min-w-9 shrink-0 items-center justify-center rounded-lg bg-neutral-100 px-1 font-mono text-xs font-semibold text-neutral-600 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                            #{{ data_get($preview, 'pull_request_id') }}
                        </div>
                        <div class="min-w-0">
                            <div class="flex flex-wrap items-center gap-2">
                                <h4 class="text-sm font-semibold text-black dark:text-fg">
                                    Preview #{{ data_get($preview, 'pull_request_id') }}
                                </h4>
                                <x-status-summary :status="data_get($preview, 'status')" title="Preview status" />
                                <x-application.restart-limit-warning :application="$preview" />
                            </div>
                        </div>
                    </div>

                    <div id="preview-header-controls-{{ data_get($preview, 'pull_request_id') }}"
                        class="flex shrink-0 flex-wrap items-center gap-2 lg:justify-end">
                        <div class="relative" x-data="{ open: false }" @click.outside="open = false"
                            @keydown.escape.window="open = false">
                            <button type="button" class="button gap-1.5" title="Preview links" @click="open = !open"
                                :aria-expanded="open" aria-haspopup="menu">
                                <x-reicon name="external-link" class="size-3.5 opacity-70" />
                                Links
                                <x-reicon name="chevron-down" class="size-3 opacity-55" />
                            </button>
                            <div x-cloak x-show="open" x-transition.origin.top.right
                                x-anchor.bottom-end.fixed.offset.4="$el.parentElement" class="listbox-panel z-[90]! w-56! min-w-56!"
                                role="menu">
                                @if (!$previewIsStopped && filled(data_get($preview, 'fqdn')))
                                    <a target="_blank" title="Open preview in a new tab"
                                        class="listbox-option justify-start! gap-2.5!"
                                        href="{{ data_get($preview, 'fqdn') }}" @click="open = false" role="menuitem">
                                        <x-reicon name="external-link" class="size-3.5 opacity-70" />
                                        <span class="min-w-0 truncate">Open preview</span>
                                    </a>
                                @endif
                                @if (str(data_get($preview, 'pull_request_html_url'))->startsWith(['https://', 'http://']))
                                    <a target="_blank" title="Open pull request in a new tab"
                                        class="listbox-option justify-start! gap-2.5!"
                                        href="{{ data_get($preview, 'pull_request_html_url') }}" @click="open = false"
                                        role="menuitem">
                                        <x-reicon name="external-link" class="size-3.5 opacity-70" />
                                        <span class="min-w-0 truncate">Open pull request</span>
                                    </a>
                                @endif
                            </div>
                        </div>

                        @if (count($parameters) > 0)
                            <div class="relative" x-data="{ open: false }" @click.outside="open = false"
                                @keydown.escape.window="open = false">
                                <button type="button" class="button gap-1.5" title="Preview logs" @click="open = !open"
                                    :aria-expanded="open" aria-haspopup="menu">
                                    <x-reicon name="browser-terminal" class="size-3.5 opacity-70" />
                                    Logs
                                    <x-reicon name="chevron-down" class="size-3 opacity-55" />
                                </button>
                                <div x-cloak x-show="open" x-transition.origin.top.right
                                    x-anchor.bottom-end.fixed.offset.4="$el.parentElement" class="listbox-panel z-[90]! w-44! min-w-44!"
                                    role="menu">
                                    <a {{ wireNavigate() }} class="listbox-option justify-start! gap-2.5!"
                                        href="{{ route('project.application.deployment.index', [...$parameters, 'pull_request_id' => data_get($preview, 'pull_request_id')]) }}"
                                        @click="open = false" role="menuitem">
                                        <x-reicon name="graph" class="size-3.5 opacity-70" />
                                        Deployment logs
                                    </a>
                                    <a {{ wireNavigate() }} class="listbox-option justify-start! gap-2.5!"
                                        href="{{ route('project.application.logs', [...$parameters, 'pull_request_id' => data_get($preview, 'pull_request_id')]) }}"
                                        @click="open = false" role="menuitem">
                                        <x-reicon name="browser-terminal" class="size-3.5 opacity-70" />
                                        Runtime logs
                                    </a>
                                </div>
                            </div>
                        @endif

                        <div class="relative" x-data="{ open: false }" @click.outside="open = false"
                        @keydown.escape.window="open = false">
                        <button type="button" class="button gap-1.5" title="Preview actions" @click="open = !open"
                            :aria-expanded="open" aria-haspopup="menu">
                            Actions
                            <span class="inline-flex transition-transform" :class="open && 'rotate-180'">
                                <x-reicon name="chevron-down" class="size-3 opacity-55" />
                            </span>
                        </button>
                        <div x-cloak x-show="open" x-transition.origin.top.right
                            x-anchor.bottom-end.fixed.offset.4="$el.parentElement" class="listbox-panel z-[90]! w-max! min-w-52!"
                            role="menu">
                            @can('deploy', $application)
                                <button type="button" class="listbox-option justify-start! gap-2.5!"
                                    wire:click="deploy({{ (int) data_get($preview, 'pull_request_id') }})"
                                    @click="open = false" role="menuitem">
                                    <x-reicon :name="$previewIsStopped ? 'play-circle' : 'refresh'" class="size-3.5 shrink-0 opacity-70" />
                                    {{ $previewIsStopped ? 'Deploy' : 'Redeploy' }}
                                </button>
                                <button type="button" class="listbox-option justify-start! gap-2.5!"
                                    wire:click="force_deploy_without_cache({{ (int) data_get($preview, 'pull_request_id') }})"
                                    @click="open = false" role="menuitem">
                                    <x-reicon name="refresh" class="size-3.5 shrink-0 opacity-70" />
                                    {{ $previewIsStopped ? 'Deploy (without cache)' : 'Redeploy (without cache)' }}
                                </button>
                                @if (!$previewIsStopped || auth()->user()->can('delete', $application))
                                    <div class="my-1 border-t border-neutral-200 dark:border-white/[0.08]"></div>
                                @endif
                                @if (!$previewIsStopped)
                                    <button type="button"
                                        class="listbox-option justify-start! gap-2.5! text-error! hover:text-error!"
                                        @click="open = false; document.getElementById('preview-stop-trigger-{{ data_get($preview, 'pull_request_id') }}')?.click()"
                                        role="menuitem">
                                        <x-reicon name="stop" class="size-3.5 shrink-0" />
                                        Stop
                                    </button>
                                @endif
                            @endcan
                            @can('delete', $application)
                                <button type="button"
                                    class="listbox-option justify-start! gap-2.5! text-error! hover:text-error!"
                                    @click="open = false; document.getElementById('preview-delete-trigger-{{ data_get($preview, 'pull_request_id') }}')?.click()"
                                    role="menuitem">
                                    <x-reicon name="trash" class="size-3.5 shrink-0" />
                                    Delete
                                </button>
                            @endcan
                        </div>
                    </div>
                    </div>

                    <div class="hidden" aria-hidden="true">
                        @if (!$previewIsStopped)
                            @can('deploy', $application)
                                <x-modal-confirmation title="Stop preview deployment?" buttonTitle="Stop"
                                    submitAction="stop({{ data_get($preview, 'pull_request_id') }})"
                                    :actions="[
                                        'This preview deployment will be stopped.',
                                        'All non-persistent preview data will be removed.',
                                    ]"
                                    :confirmWithText="false" :confirmWithPassword="false"
                                    step2ButtonText="Stop preview deployment">
                                    <x-slot:trigger>
                                        <button id="preview-stop-trigger-{{ data_get($preview, 'pull_request_id') }}"
                                            type="button"></button>
                                    </x-slot:trigger>
                                </x-modal-confirmation>
                            @endcan
                        @endif
                        @can('delete', $application)
                            <x-modal-confirmation title="Delete preview deployment?" buttonTitle="Delete"
                                isErrorButton submitAction="delete({{ data_get($preview, 'pull_request_id') }})"
                                :actions="['All containers for this preview deployment will be stopped and permanently deleted.']"
                                confirmationText="{{ data_get($preview, 'fqdn') . '/' }}"
                                confirmationLabel="Enter the preview deployment name to confirm deletion"
                                shortConfirmationLabel="Preview deployment name" :confirmWithPassword="false">
                                <x-slot:trigger>
                                    <button id="preview-delete-trigger-{{ data_get($preview, 'pull_request_id') }}"
                                        type="button"></button>
                                </x-slot:trigger>
                            </x-modal-confirmation>
                        @endcan
                    </div>
                </div>

                @if ($preview->isWaitingForApproval())
                    @php
                        $pendingCommit = $preview->pending_approval_commit;
                        $pendingCommitShort = substr($pendingCommit, 0, 7);
                        $pendingCommitUrl = $preview->pendingApprovalCommitUrl();
                    @endphp
                    <div class="mt-4 flex flex-col gap-3 rounded-lg border border-neutral-200 p-3 sm:flex-row sm:items-center sm:justify-between dark:border-white/[0.07]"
                        wire:key="preview-approval-{{ $preview->id }}-{{ $pendingCommit }}">
                        <div class="flex min-w-0 flex-col gap-1.5">
                            <div class="flex flex-wrap items-center gap-2">
                                <x-status-badge type="warning" label="Waiting for approval" />
                                @if (filled($pendingCommitUrl))
                                    <a target="_blank" title="Open commit {{ $pendingCommit }} in a new tab"
                                        class="font-mono text-xs text-neutral-600 hover:text-coollabs dark:text-fg-dim dark:hover:text-brand-light"
                                        href="{{ $pendingCommitUrl }}">{{ $pendingCommitShort }}</a>
                                @else
                                    <span class="font-mono text-xs text-neutral-600 dark:text-fg-dim">{{ $pendingCommitShort }}</span>
                                @endif
                                <x-copy-button :value="$pendingCommit" label="Copy full commit SHA" />
                            </div>
                            <p class="text-xs text-neutral-500 dark:text-fg-dim">
                                @if ($preview->is_fork_pull_request === false)
                                    An admin must review and approve this commit before Coolify deploys it.
                                @elseif ($preview->is_fork_pull_request)
                                    This pull request comes from a fork. An admin must review and approve this commit before Coolify deploys it.
                                @else
                                    Coolify does not know yet if this pull request comes from a fork, so it handles it as a fork. An admin must review and approve this commit before Coolify deploys it.
                                @endif
                            </p>
                        </div>
                        @can('approve', $preview)
                            <x-modal-confirmation title="Approve and deploy this commit?" buttonTitle="Approve and deploy"
                                isHighlightedButton
                                submitAction="approveForkCommit({{ $preview->id }}, '{{ $pendingCommit }}')"
                                :actions="[
                                    'Commit ' . $pendingCommit . ' of this fork pull request will be deployed. Make sure that this is the commit that you reviewed.',
                                    'The code of the fork runs on your server and can read the environment variables of this preview.',
                                ]"
                                :confirmWithText="false" :confirmWithPassword="false"
                                step2ButtonText="Approve and deploy" />
                        @endcan
                    </div>
                @elseif (filled($preview->pending_approval_commit))
                    <p class="mt-3 text-xs text-neutral-500 dark:text-fg-dim">
                        Commit <span class="font-mono">{{ substr($preview->pending_approval_commit, 0, 7) }}</span> waited for approval. Approval is now off, so redeploy the preview to deploy it.
                    </p>
                @elseif (filled($preview->approved_commit))
                    <p class="mt-3 text-xs text-neutral-500 dark:text-fg-dim">
                        Approved commit <span class="font-mono">{{ substr($preview->approved_commit, 0, 7) }}</span>
                    </p>
                @endif

                <div class="mt-4 border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
                    <livewire:project.application.preview-domains
                        wire:key="preview-domains-{{ $preview->id }}"
                        :preview="$preview" />

                    @if ($application->build_pack === 'dockerimage')
                        <form wire:submit="save_preview({{ (int) $preview->id }})"
                            class="application-settings-section-body is-flush mt-3 overflow-visible">
                            <div class="data-table-header grid-cols-1"><span>Docker tag</span></div>
                            <div class="p-3">
                                <x-forms.input id="previewDockerTags.{{ $preview->id }}" canGate="update"
                                    :canResource="$application"
                                    wire:change="save_preview({{ (int) $preview->id }})" />
                            </div>
                        </form>
                    @endif
                </div>
            </section>
        @empty
            <x-empty title="No preview deployments"
                description="Configure a pull request or manual preview to create an isolated deployment."
                icon-name="eye" />
        @endforelse
    </x-application.settings-section>

</div>
