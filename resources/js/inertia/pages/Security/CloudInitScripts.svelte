<script lang="ts">
    // livewire/security/cloud-init-scripts.blade.php (Livewire\Security\CloudInitScripts): the list, the "New script"
    // dialog (livewire/security/cloud-init-script-form.blade.php), and the edit dialog of each row
    // (livewire/security/cloud-init-script/show.blade.php in modal mode).
    import { useForm } from '@inertiajs/svelte';
    import CloudInitScriptEditor, { type CloudInitScriptData } from '@/components/security/CloudInitScriptEditor.svelte';
    import SecurityLayout, { type SecurityLayoutData } from '@/components/security/SecurityLayout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    let { securityLayout, scripts, create }: {
        securityLayout: SecurityLayoutData;
        scripts: (CloudInitScriptData & { updatedAgo: string })[];
        create: { teamId: number | null; url: string } | null;
    } = $props();

    let createOpen = $state(false);
    let openUuid = $state<string | null>(null);

    // livewire/security/cloud-init-script-form.blade.php
    const form = useForm({ name: '', script: '' });
    let synced = $state({ name: '', script: '' });

    function submitCreate(event: SubmitEvent): void {
        event.preventDefault();
        if (!create) {
            return;
        }
        form.transform((data) => ({ ...data, teamId: create.teamId })).post(create.url, {
            preserveScroll: true,
            preserveState: true,
            only: ['scripts', 'errors'],
            onSuccess: (page) => {
                if ((page as { flash?: Record<string, unknown> }).flash?.scriptSaved) {
                    // Livewire reset(['name', 'script']) and closeModal.
                    form.reset();
                    form.clearErrors();
                    createOpen = false;
                }
            },
            onFinish: () => {
                synced = { name: form.name, script: form.script };
            },
        });
    }
</script>

<SecurityLayout {securityLayout}>
    <SettingsSection title="Cloud-init scripts" description="Reusable initialization scripts for cloud servers." flush>
        {#snippet actions()}
            {#if create}
                <Modal title="New Cloud-Init Script" bind:open={createOpen}>
                    {#snippet trigger()}
                        <button type="button"
                            class="button button-highlighted">
                            <Reicon name="plus" class="size-3.5" />
                            New script
                        </button>
                    {/snippet}
                    <form onsubmit={submitCreate} class="application-settings-form flex w-full flex-col gap-4">
                        <Input id="name" label="Script name" helper="A recognizable name for this reusable script." required
                            bind:value={form.name} dirty={form.name !== synced.name} error={form.errors.name} />
                        <Textarea id="script" label="Script content" rows={12} monospace required
                            helper="Cloud-config YAML or another script accepted by your provider."
                            bind:value={form.script} dirty={form.script !== synced.script} error={form.errors.script} />
                        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            <button type="submit"
                                class="button button-highlighted">
                                Create script
                            </button>
                        </div>
                    </form>
                </Modal>
            {/if}
        {/snippet}

        {#if scripts.length === 0}
            <Empty title="No cloud-init scripts"
                description="Create a script to reuse it during server provisioning."
                iconName="file-content" size="sm" />
        {:else}
            <div>
                <div class="grid grid-cols-[minmax(0,1fr)_12rem_4.5rem] items-center gap-3 border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[13px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <div class="pl-11">Script</div>
                    <div>Last updated</div>
                    <div class="text-right">Actions</div>
                </div>
                {#each scripts as script (script.uuid)}
                    <div class="border-b border-neutral-200 last:border-b-0 dark:border-white/[0.07]">
                        <Modal title="Edit Cloud-Init Script" isFullWidth triggerClicks={false}
                            bind:open={() => openUuid === script.uuid, (value) => (openUuid = value ? script.uuid : null)}>
                            {#snippet trigger()}
                                <div
                                    class="grid min-h-14 w-full grid-cols-[minmax(0,1fr)_12rem_4.5rem] items-center gap-3 px-4 py-2.5 text-left transition-colors hover:bg-neutral-50 dark:hover:bg-white/[0.025]"
                                >
                                    <div class="flex min-w-0 items-center gap-3">
                                        <div
                                            class="flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg-dim">
                                            <Reicon name="file-content" class="size-4" />
                                        </div>
                                        <div class="min-w-0 flex-1">
                                            <h3
                                                class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg">
                                                {script.name}
                                            </h3>
                                        </div>
                                    </div>
                                    <div class="flex items-center">
                                        <span class="text-[10px] text-neutral-400 dark:text-fg-faint">
                                            Updated {script.updatedAgo}
                                        </span>
                                    </div>
                                    <div class="flex justify-end">
                                        <button type="button" class="icon-button" title="Edit cloud-init script"
                                            aria-label={`Edit ${script.name}`} onclick={() => (openUuid = script.uuid)}>
                                            <Reicon name="settings" class="size-3.5" />
                                        </button>
                                    </div>
                                </div>
                            {/snippet}
                            <CloudInitScriptEditor {script} ondeleted={() => (openUuid = null)} />
                        </Modal>
                    </div>
                {/each}
            </div>
        {/if}
    </SettingsSection>
</SecurityLayout>
