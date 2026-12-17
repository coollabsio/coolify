<x-application.settings-section title="Danger zone" helper="Destructive resource actions cannot be undone.">
    @can('delete', $stack)
        <x-danger-zone title="Delete stack">
            <p>
                Permanently delete <strong class="font-semibold text-black dark:text-fg">{{ $stack->name }}</strong>
                and every service of it: their containers, domains, and environment variables.
            </p>
            <x-slot:action>
                <x-modal-confirmation title="Delete stack?" buttonTitle="Delete stack" isErrorButton
                    submitAction="delete"
                    :checkboxes="$stack->volumes()->exists() || $stack->workloads()->whereHas('volumes')->exists()
                        ? [['id' => 'delete_volumes', 'label' => 'Permanently delete the persistent volumes of the services and the shared volumes of this stack, with their retained copies on every server.']]
                        : []"
                    :actions="['Permanently delete every service of this stack and remove its containers from every server.']"
                    confirmationText="{{ $stack->name }}"
                    confirmationLabel="Enter the stack name to confirm permanent deletion"
                    shortConfirmationLabel="Stack name" />
            </x-slot:action>
        </x-danger-zone>
    @else
        <x-callout type="danger" title="Insufficient permissions">
            Contact a team administrator if this stack must be deleted.
        </x-callout>
    @endcan
</x-application.settings-section>
