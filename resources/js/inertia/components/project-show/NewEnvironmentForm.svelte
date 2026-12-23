<script lang="ts">
    // livewire/project/partials/new-environment-form.blade.php: the "New Environment" modal form. ProjectShowController::
    // storeEnvironment() creates the environment and redirects to it. Like Livewire, a failure is only an error toast.
    import { useForm } from '@inertiajs/svelte';
    import Input from '@/components/ui/Input.svelte';

    let { url }: { url: string } = $props();

    const form = useForm({ name: '' });

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.post(url, { preserveScroll: true, preserveState: true });
    }
</script>

<form class="space-y-4" onsubmit={submit}>
    <!-- Livewire disables the field (wire:loading.attr) and the submit button (wire:submit) while the request runs. -->
    <Input placeholder="staging" id="name" label="Name" required disabled={form.processing} bind:value={form.name} />

    <footer
        class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        <button type="submit" class="button button-highlighted" disabled={form.processing}>
            Create environment
        </button>
    </footer>
</form>
