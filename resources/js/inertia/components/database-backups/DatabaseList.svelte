<script lang="ts">
    // The "Databases to back up" chips of livewire/project/database/backup-edit/general.blade.php: the names are
    // stored comma-separated; Enter, a comma, or leaving the field adds the typed names.
    import Reicon from '@/components/ui/Reicon.svelte';

    let { id, label, helper, value, onchange }: {
        id: string;
        label: string;
        helper: string;
        value: string | null;
        onchange: (value: string) => void;
    } = $props();

    let draft = $state('');

    const databases = $derived((value || '').split(',').map((name) => name.trim()).filter(Boolean));

    function addDatabase(): void {
        const names = draft.split(',').map((name) => name.trim()).filter(Boolean);
        if (names.length === 0) {
            return;
        }
        onchange([...new Set([...databases, ...names])].join(','));
        draft = '';
    }

    function removeDatabase(index: number): void {
        onchange(databases.filter((_, itemIndex) => itemIndex !== index).join(','));
    }

    function onkeydown(event: KeyboardEvent): void {
        if (event.key === 'Enter' || event.key === ',') {
            event.preventDefault();
            addDatabase();
        }
    }
</script>

<div class="w-full">
    <label for={id} class="mb-1.5 block text-sm font-medium">{label}</label>
    <div class="chip-input">
        {#each databases as database, index (database)}
            <span class="chip font-mono">
                <span>{database}</span>
                <button type="button" onclick={() => removeDatabase(index)} class="chip-remove" aria-label={`Remove ${database}`}>
                    <Reicon name="x" class="size-3" />
                </button>
            </span>
        {/each}
        <input {id} bind:value={draft} {onkeydown} onblur={addDatabase} type="text" placeholder="Type a database and press Enter" />
    </div>
    <p class="mt-1.5 text-xs text-neutral-500 dark:text-fg-dim">{helper}</p>
</div>
