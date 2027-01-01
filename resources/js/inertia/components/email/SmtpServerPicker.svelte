<script lang="ts" module>
    export type SmtpPreset = { value: string; label: string; host: string; port: string; encryption: string; username: string | null };
</script>

<script lang="ts">
    // livewire/partials/smtp-server-picker.blade.php: the saved SMTP servers with the rename, delete, and add actions,
    // or the notice while the form has the settings of a new server.
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    let { isNew, newName, activeName, options, presets, canUpdate = true, onswitch, onrename, onadd, ondelete, oncancel }: {
        /** The form has a new server that is not saved yet. */
        isNew: boolean;
        newName: string | null;
        activeName: string;
        options: { value: string; label: string }[];
        presets: SmtpPreset[];
        canUpdate?: boolean;
        onswitch: (id: ListboxValue) => Promise<unknown>;
        /** Resolves to true when the action succeeded. */
        onrename: (name: string) => Promise<boolean>;
        onadd: (name: string, template: ListboxValue) => Promise<boolean>;
        ondelete: () => Promise<unknown>;
        oncancel: () => void;
    } = $props();

    let selected = $state<ListboxValue>('active');
    let renameOpen = $state(false);
    let renamedName = $state('');
    let addOpen = $state(false);
    let addedName = $state('');
    let template = $state<ListboxValue>(null);

    async function switchServer(value: ListboxValue): Promise<void> {
        if (value === 'active') {
            return;
        }
        await onswitch(value);
        selected = 'active';
    }

    async function rename(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        renameOpen = false;
        if (await onrename(renamedName)) {
            renamedName = '';
        }
    }

    /** The server checks the name and the template first; an error is a toast and the dialog stays open. */
    async function add(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (await onadd(addedName, template)) {
            addOpen = false;
            addedName = '';
            template = null;
        }
    }

    async function remove(): Promise<true> {
        await ondelete();

        return true;
    }
</script>

<div class="flex flex-col gap-3 lg:col-span-3">
    {#if isNew}
        <Callout type="info" title="New SMTP server: {newName}">
            Enter the settings, then save. The server
            {activeName} stays in the server list.
            <div class="mt-2">
                <button type="button" class="button" onclick={oncancel}>Cancel</button>
            </div>
        </Callout>
    {:else}
        <div class="flex flex-wrap items-end gap-2">
            <div class="w-full sm:w-72">
                <Listbox id="selectedSmtpServer" label="SMTP server" disabled={!canUpdate} bind:value={selected}
                    {options} onchange={switchServer} />
            </div>
            {#if canUpdate}
                <ModalInput title="Rename SMTP server" bind:open={renameOpen}>
                    {#snippet content()}
                        <button type="button" class="icon-button mb-0.5" title="Rename server"
                            aria-label="Rename SMTP server {activeName}"
                            onclick={() => (renamedName = activeName)}>
                            <Reicon name="edit" class="size-3.5" />
                        </button>
                    {/snippet}
                    <form onsubmit={rename} class="application-settings-form flex flex-col gap-4">
                        <Input id="renamedSmtpServerName" bind:value={renamedName} label="Name" required
                            helper="Name to find this server in the SMTP server list." />
                        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            <button type="submit" class="button button-highlighted">
                                Save
                            </button>
                        </div>
                    </form>
                </ModalInput>
                {#if options.length > 1}
                    {#key activeName}
                        <ModalConfirmation title="Delete SMTP server?" onsubmit={remove}
                            actions={[`The SMTP server ${activeName} is deleted. Coolify then uses the next server in the list.`]}
                            confirmWithText={false} confirmWithPassword={false}
                            step2ButtonText="Delete server">
                            {#snippet trigger()}
                                <button type="button"
                                    class="icon-button mb-0.5 text-red-500 hover:text-red-600 dark:text-red-400 dark:hover:text-red-300"
                                    title="Delete server" aria-label="Delete SMTP server {activeName}">
                                    <Reicon name="trash" class="size-3.5" />
                                </button>
                            {/snippet}
                        </ModalConfirmation>
                    {/key}
                {/if}
                <ModalInput title="Add SMTP server" bind:open={addOpen}>
                    {#snippet content()}
                        <button type="button" class="button ml-2">
                            <Reicon name="plus" class="size-3.5" />
                            Add server
                        </button>
                    {/snippet}
                    <form onsubmit={add} class="application-settings-form flex flex-col gap-4">
                        <Input id="newSmtpServerName" bind:value={addedName} label="Name" placeholder="PostShiba production"
                            helper="Name to find this server in the SMTP server list." required />
                        <Listbox id="newSmtpServerTemplate" bind:value={template} label="Template"
                            placeholder="None (enter the settings yourself)"
                            helper="Fills in the host, port, and encryption of the provider. You then enter the username and password from the provider."
                            options={presets.map(({ value, label }) => ({ value, label }))} />
                        <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                            <button type="submit" class="button button-highlighted">
                                Add server
                            </button>
                        </div>
                    </form>
                </ModalInput>
            {/if}
        </div>
    {/if}
</div>
