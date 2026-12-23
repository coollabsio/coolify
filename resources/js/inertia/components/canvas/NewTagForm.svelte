<script lang="ts">
    // livewire/tags/partials/new-tag-form.blade.php: the "New tag" form of the tags list and the tags canvas. The store
    // action (CreateTag) redirects to the new tag; a validation error shows under the field, another error is a toast.
    import { useForm } from '@inertiajs/svelte';
    import Button from '@/components/ui/Button.svelte';
    import Input from '@/components/ui/Input.svelte';

    let { url }: { url: string } = $props();

    const form = useForm({ newTagName: '' });

    function submit(event: SubmitEvent): void {
        event.preventDefault();
        form.post(url, { preserveScroll: true, preserveState: true });
    }
</script>

<form class="flex w-full flex-col gap-4" onsubmit={submit}>
    <Input id="newTagName" label="Name" placeholder="production" required bind:value={form.newTagName}
        error={form.errors.newTagName} readonly={form.processing}
        helper="Lowercase, without spaces. You can add resources to the tag later." />
    <div class="flex justify-end border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
        <Button type="submit" isHighlighted disabled={form.processing}>Create tag</Button>
    </div>
</form>
