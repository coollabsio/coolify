{{-- Like a v4 service: the tasks of every service on one page. Each task runs in the container of its service. --}}
<div class="flex flex-col gap-8">
    @foreach ($workloads as $workload)
        <div wire:key="cluster-stack-tasks-{{ $workload->uuid }}" class="flex flex-col gap-2">
            <h3 class="text-sm font-semibold text-black dark:text-fg">{{ str($workload->stack_service)->headline() }}</h3>
            <livewire:project.shared.scheduled-task.all :resource="$workload" :isOneOfSeveralLists="true" :sectionId="'scheduled-tasks-section-'.$workload->uuid" wire:key="cluster-stack-scheduled-tasks-{{ $workload->uuid }}" />
        </div>
    @endforeach
</div>
