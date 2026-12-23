<script lang="ts">
    // livewire/project/add-empty.blade.php inside the "New project" dialog of the palette.
    // Web\SearchController::storeProject() creates the project; the browser then opens its production environment.
    import Input from '@/components/ui/Input.svelte';
    import { submitCreate } from './submit';

    let name = $state('');
    let description = $state('');
    let processing = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        processing = true;
        await submitCreate('/project', { name, description });
        processing = false;
    }
</script>

<!-- Like wire:submit, the fields are read-only and the submit button is disabled while the form is sent. -->
<form class="space-y-4" onsubmit={submit}>
    <div class="grid gap-4 md:grid-cols-2">
        <Input placeholder="Your project name" id="name" label="Name" required readonly={processing} bind:value={name} />
        <Input placeholder="A short project description" id="description" label="Description" readonly={processing} bind:value={description} />
    </div>

    <p
        class="rounded-lg border border-neutral-200 bg-neutral-50 px-3 py-2.5 text-[12px] text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-dim">
        A production environment will be created automatically.
    </p>

    <footer class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        <button type="submit" class="button button-highlighted" disabled={processing}>
            Create project
        </button>
    </footer>
</form>
