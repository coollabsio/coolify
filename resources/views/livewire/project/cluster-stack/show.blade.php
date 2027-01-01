<div>
    @php
        $sectionTitles = [
            'general' => 'General',
            'domains' => 'Domains',
            'environment-variables' => 'Environment Variables',
            'storages' => 'Persistent Storage',
            'backups' => 'Backups',
            'logs' => 'Runtime Logs',
            'terminal' => 'Terminal',
            'scheduled-tasks' => 'Scheduled Tasks',
            'webhooks' => 'Webhooks',
            'deployments' => 'Deployment Logs',
            'tags' => 'Tags',
            'resource-operations' => 'Resource Operations',
            'danger' => 'Danger Zone',
        ];
        $isDeploying = in_array($stack->deploy_status, ['queued', 'deploying'], true);
    @endphp

    <x-slot:title>
        {{ str($stack->name)->limit(10) }} > {{ $sectionTitles[$section] }} | Coolify
    </x-slot>

    {{-- The heading of a v4 service: status, links, and Deploy / Restart / Stop. --}}
    <nav class="w-full max-w-none pb-4 md:pb-6 lg:pb-0" wire:poll.10000ms>
        <div class="mb-3 flex min-w-0 flex-col items-start gap-2 xl:hidden">
            <div class="flex min-w-0 max-w-full items-center gap-2">
                <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{{ $stack->name }}</h1>
                <x-experimental-badge class="shrink-0" />
            </div>
            <div class="relative flex w-full min-w-0 items-center gap-2">
                <x-status-summary :status="$status" title="Stack status" />
                <x-cluster-applications.links :stack="$stack" :workloads="$workloads" compact />
                @if ($isDeploying)
                    <x-deploying-indicator :href="route('project.cluster-stack.deployments', $routeParameters)" />
                @endif
            </div>
        </div>
        <div class="w-full xl:hidden">
            @can('deploy', $stack)
                <x-cluster-applications.deployment-actions id="cluster-stack-mobile-actions" trigger-prefix="cluster-stack"
                    :is-running="$isRunning" class="mb-3 flex w-full" />
            @endcan
        </div>
        @can('deploy', $stack)
            <div class="hidden" aria-hidden="true" wire:key="cluster-stack-confirmations-{{ $isRunning ? 'running' : 'exited' }}">
                <x-modal-confirmation canGate="deploy" :canResource="$stack" title="Confirm Stack Stopping?" buttonTitle="Stop"
                    submitAction="stop" :actions="['Every service of this stack will be stopped.']"
                    :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Confirm">
                    <x-slot:trigger>
                        <button id="cluster-stack-stop-trigger" type="button">Stop</button>
                    </x-slot:trigger>
                </x-modal-confirmation>
                <x-modal-confirmation canGate="deploy" :canResource="$stack" title="Confirm Stack Restart?" buttonTitle="Restart"
                    submitAction="restart" :actions="['Every service of this stack will be restarted without a new deploy.']"
                    :confirmWithText="false" :confirmWithPassword="false" step2ButtonText="Confirm">
                    <x-slot:trigger>
                        <button id="cluster-stack-restart-trigger" type="button">Restart</button>
                    </x-slot:trigger>
                </x-modal-confirmation>
            </div>
        @endcan
        {{-- Desktop actions live in the fixed top bar so they cannot overlap page content. --}}
        @teleport('#resource-action-hud-slot')
            <div class="hidden w-full items-center xl:flex xl:w-auto">
                <div class="resource-heading-navbar application-heading-actions flex w-full min-w-0 items-center justify-start gap-1 overflow-visible xl:w-auto xl:justify-end">
                    <div class="resource-heading-actions flex shrink-0 items-center gap-0.5">
                        @if ($isDeploying)
                            <x-deploying-indicator :href="route('project.cluster-stack.deployments', $routeParameters)" class="mr-1" />
                        @endif
                        <div class="resource-heading-menus shrink-0">
                            <x-cluster-applications.links :stack="$stack" :workloads="$workloads" />
                        </div>
                        @can('deploy', $stack)
                            <x-cluster-applications.deployment-actions id="cluster-stack-desktop-actions" trigger-prefix="cluster-stack"
                                :is-running="$isRunning" />
                        @endcan
                    </div>
                </div>
            </div>
        @endteleport
    </nav>

    <section class="application-settings-workspace mt-4 w-full max-w-none lg:mt-0">
        <div class="grid min-w-0 gap-8 xl:grid-cols-[210px_minmax(0,1fr)] xl:gap-8">
            <x-cluster-stacks.sidebar :section="$section" :route-parameters="$routeParameters" :stack="$stack" />

            <div class="application-settings-form flex min-w-0 flex-col gap-6">
                @if ($stack->deploy_status === 'failed' && filled($stack->deploy_error))
                    <x-callout type="danger" title="The stack deployment failed">
                        {{ $stack->deploy_error }}
                    </x-callout>
                @elseif ($isDeploying)
                    <x-callout type="info" title="Deploying">
                        {{ $stack->hasGitSource() ? 'Each service with build: builds first. Then each service deploys after the services it depends on.' : 'Each service deploys after the services it depends on.' }}
                    </x-callout>
                @endif
                @foreach (array_filter($services, fn (array $service): bool => $service['mountsContainerSocket']) as $service)
                    <x-callout type="warning" title="The service {{ $service['service'] }} mounts the Docker socket">
                        This service mounts the Docker socket. It has full control of the server {{ $service['server'] ?? 'that it runs on' }}, including every container on it.
                    </x-callout>
                @endforeach
                @include('livewire.project.cluster-stack.partials.'.$section)
            </div>
        </div>
    </section>
</div>
