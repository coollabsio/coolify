<script lang="ts">
    // livewire/project/service/template-update-banner.blade.php: a newer template version of a one-click service, on
    // the service pages except Template. Dismiss hides it until the next version (ServiceTemplateSection::dismiss()).
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';
    import { sectionRequest } from './section';

    let { banner }: { banner: { label: string; href: string; dismiss: string } } = $props();

    let dismissing = $state(false);

    async function dismiss(): Promise<void> {
        dismissing = true;
        try {
            await sectionRequest(banner.dismiss, {}, { reload: ['layout', 'sectionProps'] });
        } finally {
            dismissing = false;
        }
    }
</script>

<div class="mb-4 flex items-center justify-between gap-3 rounded-lg px-4 py-3 text-[13px] ring-1 ring-inset bg-coollabs/[0.06] text-coollabs ring-coollabs/20 dark:bg-warning/[0.06] dark:text-warning dark:ring-warning/20">
    <a href={banner.href} use:visit class="inline-flex min-w-0 items-center gap-2 hover:underline underline-offset-4">
        <Reicon name="server-update" class="size-4 shrink-0" />
        <span class="truncate">A newer version of the {banner.label} template is available.</span>
    </a>
    <div class="flex shrink-0 items-center gap-3">
        <a href={banner.href} use:visit class="font-medium underline underline-offset-4">Review changes</a>
        <button type="button" onclick={dismiss} disabled={dismissing} title="Dismiss until the next version"
            class="flex size-6 items-center justify-center rounded-md text-coollabs/70 transition-colors hover:bg-coollabs/10 hover:text-coollabs dark:text-warning/70 dark:hover:bg-warning/10 dark:hover:text-warning">
            <Reicon name="x" class="size-3.5" />
            <span class="sr-only">Dismiss update</span>
        </button>
    </div>
</div>
