<script lang="ts">
    // livewire/project/shared/environment-variable/add.blade.php with `shared` (Livewire\Project\Shared\EnvironmentVariable\Add):
    // the "New Shared Variable" form of the shared variables canvas. Like the Blade button (@click="modalOpen = false"),
    // a submit closes the dialog; the canvas page loads again after the variable is saved.
    import { useForm } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';

    let { url, onsubmitted }: { url: string; onsubmitted: () => void } = $props();

    const form = useForm({ key: '', comment: '', value: '', is_multiline: '0' });

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        onsubmitted();
        form.transform((data) => ({ ...data, is_multiline: data.is_multiline === '1' }))
            .post(url, { preserveScroll: true, preserveState: true, onSuccess: () => form.reset() });
    }
</script>

<form class="flex w-full flex-col gap-4" onsubmit={submit}>
    <div class="grid gap-4 sm:grid-cols-2">
        <Input placeholder="NODE_ENV" id="key" label="Name" required bind:value={form.key} error={form.errors.key} />
        <Input id="comment" label="Comment" placeholder="Optional note" maxlength={256} bind:value={form.comment} error={form.errors.comment}
            helper="Add a note to document what this environment variable is used for." />
    </div>
    <div>
        {#if form.is_multiline === '1'}
            <Textarea id="value" label="Value" required class="font-sans" spellcheck bind:value={form.value} error={form.errors.value} />
        {:else}
            <Input placeholder="production" id="value" label="Value" required bind:value={form.value} error={form.errors.value} />
        {/if}
    </div>

    <div class="grid gap-4 border-t border-neutral-200 pt-4 dark:border-white/[0.07] sm:grid-cols-2">
        <Listbox id="is_multiline" label="Value type" bind:value={form.is_multiline}
            options={[{ value: '0', label: 'Single line' }, { value: '1', label: 'Multiline' }]} />
    </div>

    <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.07]">
        <Button type="submit">Add variable</Button>
    </div>
</form>
