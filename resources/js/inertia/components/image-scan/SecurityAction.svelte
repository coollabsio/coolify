<script lang="ts">
    // livewire/image-scan/partials/security-action.blade.php: one action of the Security main card, its button (with
    // a confirmation first) or its copy text. withSentence adds the sentence (the other actions); the primary action's
    // sentence is part of the image sentence. Props: action, primary, withSentence, onrun(button) runs the confirmed
    // call and resolves when it is done.
    import Button from '@/components/ui/Button.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import ModalConfirmation from '@/components/ui/ModalConfirmation.svelte';
    import type { ConfirmationResult } from '@/lib/confirmation';
    import type { CardAction, CardButton } from './types';

    let { action, primary = false, withSentence = false, onrun }: {
        action: CardAction;
        primary?: boolean;
        withSentence?: boolean;
        onrun: (button: CardButton) => Promise<ConfirmationResult>;
    } = $props();

    const code = 'max-w-full truncate rounded-md border border-neutral-200 bg-neutral-50 px-2 py-1 font-mono text-[12px] text-neutral-800 dark:border-white/[0.08] dark:bg-white/[0.04] dark:text-fg';
    // e($button['warning']) of the Blade partial: the warning is text, and ModalConfirmation renders HTML.
    const escape = (text: string): string => text.replace(/[&<>"']/g, (char) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;', '"': '&quot;', "'": '&#039;' })[char] ?? char);
</script>

<div class={['flex min-w-0 flex-col gap-2', withSentence && 'sm:flex-row sm:items-center sm:justify-between sm:gap-4']}>
    {#if withSentence}
        <p class="min-w-0 text-[13px] leading-5 text-neutral-800 dark:text-fg">{action.sentence}</p>
    {/if}

    {#if action.button !== null}
        {@const button = action.button}
        <div class="shrink-0">
            <ModalConfirmation title={button.title} buttonTitle={button.label} actions={button.actions}
                warningMessage={escape(button.warning)} confirmWithText={false} confirmWithPassword={false}
                step2ButtonText={button.label} onsubmit={() => onrun(button)}>
                {#snippet trigger()}
                    {#if primary}
                        <Button isHighlighted class="normal-case!">{button.label}</Button>
                    {:else}
                        <button type="button" class="button normal-case!">{button.label}</button>
                    {/if}
                {/snippet}
            </ModalConfirmation>
        </div>
    {:else if action.copy}
        <div class="flex min-w-0 shrink-0 items-center gap-1">
            <code class={code} title={action.copy}>{action.copy}</code>
            <CopyButton value={action.copy} label="Copy {action.copy}" />
        </div>
    {/if}
</div>
