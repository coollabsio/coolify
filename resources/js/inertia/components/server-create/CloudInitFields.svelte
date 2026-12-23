<script lang="ts" module>
    /** The cloud-init fields of the Hetzner, Vultr, and DigitalOcean forms (Livewire property names). */
    export type CloudInitState = {
        show_cloud_init_script: boolean;
        cloud_init_script: string | null;
        save_cloud_init_script: boolean;
        cloud_init_script_name: string | null;
        selected_cloud_init_script_id: number | string | null;
    };

    export const emptyCloudInit = (): CloudInitState => ({
        show_cloud_init_script: false,
        cloud_init_script: null,
        save_cloud_init_script: false,
        cloud_init_script_name: null,
        selected_cloud_init_script_id: null,
    });

    /** Whether the summary lists "Cloud-init" (Hetzner, DigitalOcean). */
    export function hasCloudInit(state: CloudInitState): boolean {
        return state.show_cloud_init_script || filled(state.cloud_init_script) || filled(state.selected_cloud_init_script_id);
    }

    /** Laravel filled(): not null and not a blank string. */
    export function filled(value: unknown): boolean {
        return value !== null && value !== undefined && String(value).trim() !== '';
    }
</script>

<script lang="ts">
    // The cloud-init part of the "Advanced options" card of livewire/server/new/by-hetzner.blade.php,
    // by-digital-ocean.blade.php (behind "Add cloud-init script"), and by-vultr.blade.php (always shown).
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox, { type ListboxValue } from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { requestCreate, withTeam } from './api';

    let { state = $bindable(), scripts, scriptUrl, teamId, alwaysShown = false, clearsNameWhenUnsaved = true, errors, synced, onlive }: {
        state: CloudInitState;
        scripts: { id: number; name: string }[];
        /** The URL of a saved script, with __id__ for its id. */
        scriptUrl: string;
        teamId: number | null;
        /** Vultr: no "Add cloud-init script" button. */
        alwaysShown?: boolean;
        /** updatedSaveCloudInitScript(): unchecking "Save this script for later" clears the name (not on Vultr). */
        clearsNameWhenUnsaved?: boolean;
        errors: Record<string, string>;
        /** The values that Livewire last received, for wire:dirty. */
        synced: CloudInitState;
        /** A Livewire request (wire:model.live, wire:click) sends every deferred field: the form marks them all synced. */
        onlive: () => void;
    } = $props();

    const scriptOptions = $derived([
        { value: '', label: 'Start with an empty script' },
        ...scripts.map((script) => ({ value: script.id, label: script.name })),
    ]);
    const collapsed = $derived(!alwaysShown && !state.show_cloud_init_script && !filled(state.cloud_init_script) && !filled(state.selected_cloud_init_script_id));

    // wire:model.live: updatedSelectedCloudInitScriptId() loads the saved script.
    async function scriptSelected(value: ListboxValue): Promise<void> {
        if (value) {
            const answer = await requestCreate<{ name: string; script: string }>(withTeam(scriptUrl.replace('__id__', String(value)), teamId), { method: 'GET' });
            if (answer?.script !== undefined) {
                state.cloud_init_script = answer.script;
                state.cloud_init_script_name = answer.name;
                if (!alwaysShown) {
                    state.show_cloud_init_script = true;
                }
            }
        }
        onlive();
    }

    // updatedSaveCloudInitScript() (Livewire runs it with the next request; here it runs at once).
    function saveToggled(checked: boolean): void {
        if (!checked && clearsNameWhenUnsaved) {
            state.cloud_init_script_name = null;
        }
    }

    // clearCloudInitScript()
    function clear(): void {
        state.selected_cloud_init_script_id = null;
        state.cloud_init_script = '';
        state.cloud_init_script_name = '';
        state.save_cloud_init_script = false;
        if (!alwaysShown) {
            state.show_cloud_init_script = false;
        }
        onlive();
    }
</script>

<div class="border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
    {#if collapsed}
        <button type="button" class="button" onclick={() => { state.show_cloud_init_script = true; onlive(); }}>
            <Reicon name="plus" class="size-3.5" />
            Add cloud-init script
        </button>
    {:else}
        <div class="flex flex-col gap-4">
            <div class="grid items-end gap-3 lg:grid-cols-[minmax(0,1fr)_auto]">
                <Listbox id="selected_cloud_init_script_id" label="Saved cloud-init script" options={scriptOptions}
                    bind:value={state.selected_cloud_init_script_id} error={errors.selected_cloud_init_script_id} onchange={scriptSelected} />
                <button type="button" class="button" onclick={clear}>Clear</button>
            </div>
            <Textarea id="cloud_init_script" label="Cloud-init script" rows={8} monospace
                bind:value={() => state.cloud_init_script ?? '', (value) => (state.cloud_init_script = value)}
                dirty={(state.cloud_init_script ?? '') !== (synced.cloud_init_script ?? '')} error={errors.cloud_init_script} />
            <div class="grid items-end gap-4 lg:grid-cols-2">
                <Checkbox id="save_cloud_init_script" label="Save this script for later"
                    bind:checked={state.save_cloud_init_script} onchange={saveToggled} />
                {#if state.save_cloud_init_script}
                    <Input id="cloud_init_script_name" label="Saved script name"
                        bind:value={() => state.cloud_init_script_name ?? '', (value) => (state.cloud_init_script_name = value)}
                        dirty={(state.cloud_init_script_name ?? '') !== (synced.cloud_init_script_name ?? '')} error={errors.cloud_init_script_name} />
                {/if}
            </div>
        </div>
    {/if}
</div>
