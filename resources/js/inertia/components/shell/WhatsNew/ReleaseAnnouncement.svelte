<script lang="ts" module>
    /** UserChangelogRead::currentAnnouncement(): the release highlights of the installed version (config/announcements.php). */
    export type ReleaseAnnouncementData = { identifier: string; title: string; body?: string; items?: string[] };
</script>

<script lang="ts">
    // The announcement dialog of livewire/settings-dropdown.blade.php (:announcement, in livewire:layout-popups):
    // shown once after an upgrade. "Got it", Escape, and "View full changelog" dismiss it for the user
    // (Web\WhatsNewController::dismissAnnouncement()); "View full changelog" then opens the What's new modal.
    import Button from '@/components/ui/Button.svelte';
    import WhatsNewModal from './WhatsNewModal.svelte';

    let { announcement, currentVersion }: { announcement: ReleaseAnnouncementData; currentVersion: string } = $props();

    let dialog = $state<HTMLDialogElement>();
    let dismissed = $state(false);
    let whatsNewOpen = $state(false);

    $effect(() => {
        if (dialog && !dismissed && !dialog.open) {
            dialog.showModal();
        }
    });

    function dismiss(): void {
        if (dismissed) {
            return;
        }
        dismissed = true;
        dialog?.close();
        const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
        fetch('/shell/whats-new/announcement/dismiss', {
            method: 'POST',
            headers: { Accept: 'application/json', 'X-Requested-With': 'XMLHttpRequest', 'X-CSRF-TOKEN': token },
        }).catch(() => {
            // Offline: the dialog shows again on the next page load, as after a failed Livewire call.
        });
    }

    function openChangelog(): void {
        dismiss();
        whatsNewOpen = true;
    }
</script>

{#if !dismissed}
    <dialog bind:this={dialog} oncancel={(event) => { event.preventDefault(); dismiss(); }}
        aria-labelledby="release-title" aria-describedby={announcement.body ? 'release-summary' : undefined}
        class="m-auto max-h-[90dvh] w-[calc(100%-2rem)] max-w-md overflow-y-auto rounded-xl border border-neutral-200 bg-white p-5 text-inherit shadow-modal backdrop:bg-black/55 dark:border-white/10 dark:bg-surface">
        <p class="text-xs font-medium text-neutral-500 dark:text-fg-dim">What's new in Coolify {currentVersion}</p>
        <h2 id="release-title" class="mt-2 text-lg font-semibold">{announcement.title}</h2>
        {#if announcement.body}
            <p id="release-summary" class="mt-2 text-sm leading-6 text-neutral-600 dark:text-fg-dim">
                {announcement.body}
            </p>
        {/if}
        {#if announcement.items?.length}
            {#if announcement.body}
                <h3 class="mt-4 text-sm font-medium">Also in this release</h3>
            {/if}
            <ul class="mt-2 list-disc space-y-2 pl-5 text-sm leading-5 text-neutral-600 dark:text-fg-dim">
                {#each announcement.items as item, index (index)}
                    <li>{item}</li>
                {/each}
            </ul>
        {/if}
        <div class="mt-5 flex flex-wrap items-center justify-between gap-3">
            <button type="button" onclick={openChangelog} class="text-sm underline underline-offset-4">View full changelog</button>
            <!-- svelte-ignore a11y_autofocus -->
            <Button autofocus isHighlighted onclick={dismiss}>Got it</Button>
        </div>
    </dialog>
{/if}
<WhatsNewModal bind:open={whatsNewOpen} />
