<script lang="ts">
    // livewire/project/edit.blade.php (Livewire\Project\Edit) with livewire/project/delete-project.blade.php
    // (App\Http\Controllers\Web\Project\ProjectEditController). Like Livewire, a failed save is an error toast.
    import ImageUpload from '@/components/profile/ImageUpload.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import UnsavedBar from '@/components/ui/UnsavedBar.svelte';
    import { submitConfirmation } from '@/lib/confirmation';
    import { detailsForm } from '@/lib/detailsForm.svelte';

    type Fields = { name: string; description: string | null };

    let { project, values, urls }: {
        project: Fields & { uuid: string; iconUrl: string | null };
        /** The submitted values after a failed save (the Livewire properties keep them). */
        values: Partial<Record<keyof Fields, unknown>> | null;
        urls: { update: string; icon: string; destroy: string };
    } = $props();

    const details = detailsForm('project', (): Fields => ({ name: project.name, description: project.description }), () => values);
    const { form, isDirty, isFormDirty, send } = details;

    function submit(): void {
        send('post', urls.update, { ...form });
    }

    function removeIcon(): void {
        send('delete', urls.icon, {});
    }
</script>

<div>
    <div class="w-full max-w-none">
        <header class="mb-5">
            <h1 class="truncate text-[24px]! leading-7! font-semibold! tracking-tight!">{project.name}</h1>
            <p class="mt-1 text-[13px] text-neutral-500 dark:text-fg-dim">Project settings</p>
        </header>

        <div class="flex flex-col gap-6">
        <form onsubmit={(event) => { event.preventDefault(); submit(); }}>
            <UnsavedBar dirty={isFormDirty()} saving={details.busy} onsave={submit} />
            <section class="application-settings-section">
                <div class="application-settings-section-header">
                    <div>
                        <h2>Project details</h2>
                        <p>Icon, name, and description shown across the dashboard.</p>
                    </div>
                </div>
                <div class="application-settings-section-body grid gap-4 sm:grid-cols-2">
                    <div class="sm:col-span-2">
                        <div class="mb-2 text-sm font-medium leading-4">Icon</div>
                        <div class="flex items-center gap-4">
                            <div class="flex size-16 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-neutral-200 text-neutral-700 dark:bg-white/[0.1] dark:text-fg">
                                {#if project.iconUrl}
                                    <img src={project.iconUrl}
                                        alt="{project.name} icon" class="h-full w-full object-cover">
                                {:else}
                                    <Reicon name="projects" class="size-6" />
                                {/if}
                            </div>
                            <ImageUpload url={urls.icon} field="icon" fileName="project-icon.jpg"
                                hint="JPG, PNG, or WebP. Shown in the projects list." hasImage={!!project.iconUrl} onremove={removeIcon} />
                        </div>
                    </div>
                    <Input label="Name" id="name" disabled={details.busy} bind:value={form.name} dirty={isDirty('name')} />
                    <Input label="Description" id="description" disabled={details.busy} bind:value={form.description} dirty={isDirty('description')} />
                </div>
            </section>
        </form>

        <section
            class="overflow-hidden rounded-[10px] border border-red-300 bg-red-50/80 dark:border-red-500/25 dark:bg-red-500/[0.06]">
            <div class="flex items-start justify-between gap-4 px-5 py-4">
                <div>
                    <h2 class="text-sm font-semibold text-red-800 dark:text-red-300">Delete project</h2>
                    <p class="mt-1 max-w-2xl text-sm text-red-700/80 dark:text-red-200/70">
                        Empty the project before permanently deleting it.
                    </p>
                </div>
                <ModalConfirmation title="Confirm Project Deletion?" buttonTitle="Delete Project" isErrorButton
                    actions={['This will delete the selected project', 'All Environments inside the project will be deleted as well.']}
                    confirmationLabel="Please confirm the execution of the actions by entering the Project Name below"
                    shortConfirmationLabel="Project Name" confirmationText={project.name} confirmWithPassword={false}
                    step2ButtonText="Permanently Delete"
                    onsubmit={(payload) => submitConfirmation(urls.destroy, payload, { method: 'DELETE' })} />
            </div>
        </section>
        </div>
    </div>
</div>
