<div>
    <x-slot:title>
        {{ data_get_str($project, 'name')->limit(10) }} > New | Coolify
    </x-slot>
    <x-session-toasts />
    @if ($clusterError)
        <x-callout type="danger" :title="$clusterErrorTitle" class="mb-4">{{ $clusterError }}</x-callout>
    @endif
    @if ($pendingType)
        <div @if ($createOnLoad) wire:init="createChosenResource" @endif class="mx-auto flex max-w-md flex-col items-center pt-24 text-center">
            @if ($pendingLogo)
                <img src="{{ $pendingLogo }}" alt="" class="mb-4 size-10 object-contain" />
            @else
                <x-reicon name="database" class="mb-4 size-8 text-neutral-400 dark:text-fg-faint" />
            @endif
            @if ($createOnLoad)
                <h2 class="empty-state-title">Creating {{ $pendingName }}</h2>
                <p class="empty-state-description text-[13px]">Setting up the resource. You will be redirected when it is ready.</p>
                <x-loading text="Creating..." class="mt-4" />
            @else
                <h2 class="empty-state-title">Create {{ $pendingName }}?</h2>
                <p class="empty-state-description text-[13px]">This link creates a new resource. Nothing is created until you confirm.</p>
                @if ($databaseImage)
                    <p class="empty-state-description font-mono text-[13px] break-all">{{ $databaseImage }}</p>
                @endif
                <x-forms.button isHighlighted wire:click="createResource" class="mt-4">Create</x-forms.button>
            @endif
        </div>
    @elseif ($type === 'public')
        <livewire:project.new.public-git-repository :type="$type" />
    @elseif ($type === 'private-gh-app')
        <livewire:project.new.github-private-repository :type="$type" />
    @elseif ($type === 'private-gitlab-app')
        <livewire:project.new.gitlab-private-repository :type="$type" />
    @elseif ($type === 'private-gitea-app')
        <livewire:project.new.gitea-private-repository :type="$type" />
    @elseif ($type === 'private-deploy-key')
        <livewire:project.new.github-private-repository-deploy-key :type="$type" />
    @elseif ($type === 'dockerfile')
        <livewire:project.new.simple-dockerfile :type="$type" />
    @elseif ($type === 'docker-compose-empty')
        <livewire:project.new.docker-compose :type="$type" />
    @elseif ($type === 'docker-image')
        <livewire:project.new.docker-image :type="$type" />
    @elseif ($type === 'cluster-git-repository')
        <livewire:project.new.cluster-git-repository />
    @elseif ($type === 'cluster-private-gh-app')
        <livewire:project.new.cluster-github-private-repository />
    @elseif ($type === 'cluster-private-gitlab-app')
        <livewire:project.new.cluster-git-app-private-repository kind="gitlab-app" />
    @elseif ($type === 'cluster-private-gitea-app')
        <livewire:project.new.cluster-git-app-private-repository kind="gitea-app" />
    @elseif ($type === 'cluster-private-deploy-key')
        <livewire:project.new.cluster-github-private-repository-deploy-key />
    @elseif ($type === 'cluster-dockerfile')
        <livewire:project.new.cluster-dockerfile />
    @elseif ($type === 'static-archive')
        <livewire:project.new.static-archive />
    @else
        <livewire:project.new.select />
    @endif
</div>
