<script lang="ts">
    // livewire/team/create.blade.php inside the "New team" dialog (palette and team switcher).
    // Web\SearchController::storeTeam() creates the team and switches to it; the browser then opens the team page.
    import Input from '@/components/ui/Input.svelte';
    import { submitCreate } from './submit';

    let name = $state('');
    let description = $state('');
    let processing = $state(false);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        processing = true;
        await submitCreate('/team', { name, description });
        processing = false;
    }
</script>

<form class="application-settings-form flex w-full flex-col gap-4" onsubmit={submit}>
    <Input id="name" label="Name" required readonly={processing} bind:value={name} />
    <Input id="description" label="Description" readonly={processing} bind:value={description} />
    <div class="flex justify-end">
        <button type="submit" class="button button-highlighted" disabled={processing}>
            Create team
        </button>
    </div>
</form>
