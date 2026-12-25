<script lang="ts">
    // livewire/project/service/template-update.blade.php (Sections\ServiceTemplateSection): the template status of a
    // one-click service, the changes of the latest template version (review: select hunks; edit: a diff editor with
    // the current compose on the left), and the compose history. The browser keeps the review state like the
    // Livewire properties acceptedHunks, mode, editorContent, and editorSeededSignature.
    import { untrack } from 'svelte';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import MonacoEditor from '@/components/ui/MonacoEditor.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { sectionRequest, type SectionResource } from '../section';

    type Hunk = { index: number; lines: { type: 'add' | 'remove' | 'context' | string; text: string }[] };

    let { sectionProps }: {
        resource: SectionResource;
        sectionProps: {
            canUpdate: boolean;
            hasTemplate: boolean;
            updateAvailable: boolean;
            latestUpdatedAt: string | null;
            reviewedHash: string | null;
            currentCompose: string;
            latestCompose: string;
            hunks: Hunk[];
            keep: number;
            /** The Go server hides the Compose files from a user who can only read the service. */
            composeHidden?: boolean;
            revisions: { id: number; createdAt: string; createdAtHuman: string; compose: string }[];
            urls: { dismiss: string; seed: string; apply: string; replaceAll: string; applyEditor: string; restore: string };
        };
    } = $props();

    const canUpdate = $derived(sectionProps.canUpdate);
    const reload = ['sectionProps', 'layout'];

    let mode = $state<'review' | 'edit'>('review');
    let accepted = $state<Record<number, boolean>>({});
    let editorContent = $state<string | null>(null);
    let editorSeededSignature: string | null = null;
    let busy = $state<string | null>(null);
    // The template version that the user reviews (Livewire #[Locked] $reviewedTemplateHash): it changes only after a
    // reset, so a template that moves on while the page is open is not applied.
    // svelte-ignore state_referenced_locally
    let reviewedHash = $state(sectionProps.reviewedHash);

    const acceptedIndexes = $derived(Object.entries(accepted).filter(([, on]) => on).map(([index]) => Number(index)).sort((a, b) => a - b));
    const hasSelection = $derived(acceptedIndexes.length > 0);
    const hasHunks = $derived(sectionProps.hunks.length > 0);
    const editorValue = $derived(editorContent ?? '');

    /** Livewire resetReviewState(), after a save or a template that changed since the render. */
    function resetReviewState(): void {
        accepted = {};
        editorContent = null;
        editorSeededSignature = null;
        mode = 'review';
        reviewedHash = untrack(() => sectionProps.reviewedHash);
    }

    let resetPending = false;
    $effect.pre(() => {
        void sectionProps;
        untrack(() => {
            if (resetPending) {
                resetPending = false;
                resetReviewState();
            }
        });
    });

    /** Sends a change; an answer with `reset` resets the review state once the reloaded props arrive. */
    async function send(name: string, url: string, data: Record<string, unknown> = {}): Promise<boolean> {
        busy = name;
        try {
            const result = await sectionRequest<{ reset?: boolean }>(url, { reviewedHash, ...data }, { reload });
            if (result.body?.reset) {
                resetPending = true;
            }
            return result.ok;
        } finally {
            busy = null;
        }
    }

    async function setMode(next: 'review' | 'edit'): Promise<void> {
        if (next === 'review') {
            mode = 'review';
            return;
        }
        const signature = acceptedIndexes.join(',');
        // Re-seed the editable (right) side when first entering edit mode, or when the hunk selection changed since
        // the last seed. Manual edits survive as long as the selection is unchanged.
        if (editorContent === null || signature !== editorSeededSignature) {
            busy = 'setMode';
            const result = await sectionRequest<{ content: string }>(sectionProps.urls.seed, { accepted: acceptedIndexes }, { reload: [] });
            busy = null;
            if (!result.ok || result.body === null) {
                return;
            }
            editorContent = result.body.content;
            editorSeededSignature = signature;
        }
        mode = 'edit';
    }

    const lineClass = (type: string): string =>
        type === 'add'
            ? 'bg-emerald-500/10 text-emerald-700 dark:text-emerald-300'
            : type === 'remove'
              ? 'bg-red-500/10 text-red-700 dark:text-red-300'
              : 'text-neutral-500 dark:text-fg-dim';
    const linePrefix = (type: string): string => (type === 'add' ? '+' : type === 'remove' ? '-' : ' ');
    const tabClass = (active: boolean): string[] => [
        'rounded-md px-2.5 py-1 text-[12px] font-medium transition-colors',
        active ? 'control-selected' : 'text-neutral-400 hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg',
    ];
</script>

<div class="application-settings-workspace flex flex-col gap-6">
    {#if !sectionProps.hasTemplate}
        <SettingsSection title="Template" helper="Review and adopt changes from the latest version of this one-click template.">
            <Empty size="sm" title="No template linked"
                description="This service is not linked to a known one-click template, so there is nothing to compare.">
                {#snippet icon()}<Reicon name="layers" class="size-8" />{/snippet}
            </Empty>
        </SettingsSection>
    {:else}
        <SettingsSection title="Template" helper="Review and adopt changes from the latest version of this one-click template.">
            {#snippet actions()}
                {#if sectionProps.updateAvailable}
                    <Button authDisabled={!canUpdate} loading={busy === 'dismiss'} onclick={() => send('dismiss', sectionProps.urls.dismiss)}>
                        Dismiss update
                    </Button>
                {/if}
            {/snippet}

            <div class="flex flex-col gap-3">
                <div class="flex flex-wrap items-center gap-2">
                    {#if sectionProps.updateAvailable}
                        <StatusBadge label="Update available" type="warning" />
                    {:else}
                        <StatusBadge label="Up to date" type="success" />
                    {/if}
                    {#if sectionProps.latestUpdatedAt}
                        <span class="text-[13px] text-neutral-500 dark:text-fg-dim">
                            Latest template version: {sectionProps.latestUpdatedAt}
                        </span>
                    {/if}
                </div>

                {#if sectionProps.updateAvailable}
                    <Callout type="info" title="A newer template version is available">
                        Cherry-pick the changes in review mode, or switch to edit mode to adjust the compose by
                        hand. Redeploy the service afterwards for the changes to take effect.
                    </Callout>
                {/if}
            </div>
        </SettingsSection>

        {#if sectionProps.composeHidden}
            <SettingsSection title="Compose">
                <p class="text-[13px] text-neutral-500 dark:text-fg-dim">You need write access on this service to see its Compose file.</p>
            </SettingsSection>
        {:else}
            <SettingsSection title="Compose"
                helper="Review the template's changes hunk by hunk, or edit the compose directly. Environment variables live in the compose, so their changes appear here too.">
                {#snippet actions()}
                    <div class="flex h-9 items-center rounded-lg border border-neutral-200 bg-white p-0.5 dark:border-white/[0.08] dark:bg-white/[0.06]"
                        role="tablist" aria-label="Compose mode">
                        <button type="button" role="tab" aria-selected={mode === 'review'} class={tabClass(mode === 'review')}
                            onclick={() => setMode('review')}>
                            Review changes
                        </button>
                        <button type="button" role="tab" aria-selected={mode === 'edit'} class={tabClass(mode === 'edit')}
                            onclick={() => setMode('edit')}>
                            Edit compose
                        </button>
                    </div>
                {/snippet}

                {#if mode === 'review'}
                    <div>
                        {#each sectionProps.hunks as hunk, position (hunk.index)}
                            <div class={['overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]', position > 0 && 'mt-3']}>
                                <div class="border-b border-neutral-200 dark:border-white/[0.08]">
                                    <Checkbox id="acceptedHunks.{hunk.index}" label="Change {hunk.index + 1}" fullWidth disabled={!canUpdate}
                                        checked={accepted[hunk.index] ?? false} onchange={(checked) => (accepted[hunk.index] = checked)} />
                                </div>
                                <pre class="overflow-x-auto p-3 font-mono text-xs leading-5">{#each hunk.lines as line, lineIndex (lineIndex)}<div class={lineClass(line.type)}><span class="select-none">{linePrefix(line.type)} </span>{line.text}</div>{/each}</pre>
                            </div>
                        {:else}
                            <p class="text-[13px] text-neutral-500 dark:text-fg-dim">
                                Your compose already matches the latest template.
                            </p>
                        {/each}

                        <div class="mt-4 flex flex-wrap items-center gap-2">
                            <Button isHighlighted authDisabled={!canUpdate} disabled={!hasSelection}
                                tooltip={canUpdate ? 'Select at least one change to apply.' : null}
                                loading={busy === 'apply'} onclick={() => send('apply', sectionProps.urls.apply, { accepted: acceptedIndexes })}>
                                Apply selected changes
                            </Button>
                            <ModalConfirmation title="Replace with the latest template?" buttonTitle="Replace with latest"
                                actions={['Your entire compose is replaced with the latest template.', 'Your compose customizations are removed.']}
                                warningMessage="You can undo this: the History section keeps your current compose."
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Replace"
                                authDisabled={!canUpdate} disabled={!hasHunks}
                                disabledTooltip={canUpdate ? 'Your compose already matches the latest template.' : null}
                                onsubmit={async () => {
                                    await send('replaceAll', sectionProps.urls.replaceAll);
                                    return true;
                                }} />
                        </div>
                    </div>
                {:else}
                    <div class="flex flex-col gap-3">
                        <div class="flex flex-wrap items-center justify-between gap-2">
                            <div class="flex items-center gap-3 text-[12px] text-neutral-500 dark:text-fg-dim">
                                <span class="inline-flex items-center gap-1.5">
                                    <span class="size-2 rounded-full bg-neutral-300 dark:bg-white/25"></span>
                                    Left: your current compose (read-only)
                                </span>
                                <span class="inline-flex items-center gap-1.5">
                                    <span class="size-2 rounded-full bg-emerald-500"></span>
                                    Right: editable, saved on apply
                                </span>
                            </div>
                            <div class="flex flex-wrap items-center gap-2">
                                <Button authDisabled={!canUpdate} disabled={editorValue === sectionProps.latestCompose}
                                    tooltip={canUpdate ? 'The editor already matches the latest template.' : null}
                                    onclick={() => (editorContent = sectionProps.latestCompose)}>
                                    Reset to latest template
                                </Button>
                                <Button authDisabled={!canUpdate} disabled={editorValue === sectionProps.currentCompose}
                                    tooltip={canUpdate ? 'The editor already matches your current compose.' : null}
                                    onclick={() => (editorContent = sectionProps.currentCompose)}>
                                    Discard template changes
                                </Button>
                            </div>
                        </div>

                        <div class="compose-editor-container min-h-[24rem] overflow-hidden rounded-lg border border-neutral-200 bg-white dark:border-white/[0.10] dark:bg-[#0b0b0c]"
                            style="--editor-height: clamp(24rem, calc(100dvh - 25rem), 48rem)">
                            {#key sectionProps.currentCompose}
                                <MonacoEditor id="editorContent" name="editorContent" language="yaml" readonly={!canUpdate} autofocus
                                    original={sectionProps.currentCompose} value={editorValue} onchange={(next) => (editorContent = next)} />
                            {/key}
                        </div>

                        <div class="flex flex-wrap items-center gap-2">
                            <Button isHighlighted authDisabled={!canUpdate}
                                disabled={editorValue.trim() === '' || editorValue === sectionProps.currentCompose}
                                tooltip={canUpdate ? 'Edit the compose to apply a change.' : null}
                                loading={busy === 'applyEditor'} onclick={() => send('applyEditor', sectionProps.urls.applyEditor, { content: editorValue })}>
                                Apply compose
                            </Button>
                            <span class="text-[12px] text-neutral-500 dark:text-fg-dim">
                                Saved as your compose after a YAML check. Redeploy for it to take effect.
                            </span>
                        </div>
                    </div>
                {/if}
            </SettingsSection>

            <SettingsSection title="History"
                helper="Your compose before each of the last {sectionProps.keep} template changes or restores. Restoring keeps the current compose in the history, so you can undo it.">
                {#each sectionProps.revisions as revision, position (revision.id)}
                    <details class={['group overflow-hidden rounded-lg border border-neutral-200 dark:border-white/[0.08]', position > 0 && 'mt-3']}>
                        <summary class="flex cursor-pointer list-none items-center justify-between gap-3 px-3 py-2 text-[13px]">
                            <span class="inline-flex min-w-0 items-center gap-2">
                                <Reicon name="chevron-down" class="size-3.5 shrink-0 -rotate-90 transition-transform group-open:rotate-0" />
                                <span class="truncate" title={revision.createdAt}>Before the change {revision.createdAtHuman}</span>
                            </span>
                            <ModalConfirmation title="Restore this compose?" buttonTitle="Restore"
                                actions={['Your current compose is replaced with this version.']}
                                warningMessage="You can undo this: the History section keeps your current compose."
                                confirmWithText={false} confirmWithPassword={false} step2ButtonText="Restore" authDisabled={!canUpdate}
                                onsubmit={async () => {
                                    await send('restore', sectionProps.urls.restore, { revisionId: revision.id });
                                    return true;
                                }} />
                        </summary>
                        <pre class="max-h-96 overflow-auto border-t border-neutral-200 p-3 font-mono text-xs leading-5 text-neutral-600 dark:border-white/[0.08] dark:text-fg-dim">{revision.compose}</pre>
                    </details>
                {:else}
                    <p class="text-[13px] text-neutral-500 dark:text-fg-dim">No template changes applied yet.</p>
                {/each}
            </SettingsSection>
        {/if}
    {/if}
</div>
