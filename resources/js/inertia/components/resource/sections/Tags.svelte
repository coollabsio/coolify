<script lang="ts">
    // livewire/project/shared/tags.blade.php (Sections\TagsSection): assign, add, and remove the tags of a resource.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Tag = { id: number; name: string };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            canCreateTags: boolean;
            assigned: Tag[];
            available: Tag[];
            urls: { add: string; attach: string; detach: string };
        };
    } = $props();

    let newTags = $state('');
    let error = $state<string | null>(null);
    let busy = $state<string | null>(null);

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        busy = 'add';
        const result = await sectionRequest(sectionProps.urls.add, { newTags });
        busy = null;
        error = result.errors.newTags ?? null;
        if (result.ok) {
            newTags = '';
        }
    }

    async function attach(tag: Tag): Promise<void> {
        busy = `attach-${tag.id}`;
        await sectionRequest(sectionProps.urls.attach, { id: tag.id });
        busy = null;
    }

    async function detach(tag: Tag): Promise<void> {
        busy = `detach-${tag.id}`;
        await sectionRequest(sectionProps.urls.detach, { id: tag.id });
        busy = null;
    }
</script>

<div class="flex flex-col gap-6">
    <SettingsSection id="tag-assignment-section" title="Tags"
        helper="Organize this resource with reusable team tags. Separate multiple tag names with spaces.">
        {#if sectionProps.canUpdate}
            <form onsubmit={submit} class="grid gap-4 md:grid-cols-[minmax(0,1fr)_auto] md:items-end">
                <Input id="newTags" label="Tag names" bind:value={newTags} {error}
                    helper={sectionProps.canCreateTags
                        ? 'Existing tags are assigned automatically. New names create team tags.'
                        : 'Existing tags are assigned automatically. Creating a new team tag needs team-wide write access.'}
                    placeholder="production api customer-a" />
                <Button type="submit" class="button-highlighted" loading={busy === 'add'}>
                    <Reicon name="plus" class="size-3.5" />
                    Add tags
                </Button>
            </form>
        {:else}
            <Callout type="danger" title="Insufficient permissions">
                You do not have permission to manage tags for this resource.
            </Callout>
        {/if}
    </SettingsSection>

    <SettingsSection id="assigned-tags-section" title="Assigned tags" helper="Tags currently attached to this resource." flush>
        {#each sectionProps.assigned as tag (tag.id)}
            <div class="flex min-h-12 items-center gap-3 border-b border-neutral-200 px-4 py-2.5 last:border-b-0 dark:border-white/[0.07]">
                <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-neutral-100 text-neutral-500 ring-1 ring-neutral-200 dark:bg-white/[0.05] dark:text-fg-dim dark:ring-white/[0.07]">
                    <Reicon name="tags" class="size-4" />
                </div>
                <span class="min-w-0 flex-1 truncate text-sm font-medium text-black dark:text-fg">
                    {tag.name}
                </span>
                {#if sectionProps.canUpdate}
                    <Button isError class="h-7!" loading={busy === `detach-${tag.id}`} onclick={() => detach(tag)}>
                        Remove
                    </Button>
                {/if}
            </div>
        {:else}
            <Empty size="sm" title="No tags assigned" description="Add a tag above or select one from your team's available tags." iconName="tags" />
        {/each}
    </SettingsSection>

    {#if sectionProps.canUpdate && sectionProps.available.length > 0}
        <SettingsSection id="available-tags-section" title="Available tags" helper="Assign an existing team tag with one click.">
            <div class="flex flex-wrap gap-2">
                {#each sectionProps.available as tag (tag.id)}
                    <Button loading={busy === `attach-${tag.id}`} onclick={() => attach(tag)}>
                        <Reicon name="plus" class="size-3.5 text-coollabs dark:text-brand-light" />
                        {tag.name}
                    </Button>
                {/each}
            </div>
        </SettingsSection>
    {/if}
</div>
