<script lang="ts">
    // livewire/project/add-empty.blade.php: the "New Project" form. ProjectController::store() creates the
    // project and redirects to its production environment. Like Livewire, a failure is only an error toast.
    import { useForm } from '@inertiajs/svelte';
    import Input from '@/components/ui/Input.svelte';

    let { url }: { url: string } = $props();

    const form = useForm({ name: '', description: '' });

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.post(url, { preserveScroll: true, preserveState: true });
    }
</script>

<!-- Like wire:submit, the fields are read-only and the submit button is disabled while the form is sent. -->
<form class="space-y-4" onsubmit={submit}>
    <div class="grid gap-4 md:grid-cols-2">
        <Input placeholder="Your project name" id="name" label="Name" required readonly={form.processing} bind:value={form.name} />
        <Input placeholder="A short project description" id="description" label="Description" readonly={form.processing} bind:value={form.description} />
    </div>

    <p
        class="rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-dim">
        A production environment will be created automatically.
    </p>

    <footer class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        <button type="submit" class="button button-highlighted" disabled={form.processing}>
            Create project
        </button>
    </footer>
</form>
