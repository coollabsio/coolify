<script lang="ts">
    // livewire/help.blade.php: the form of the "How can we help?" modal. It posts to Web\FeedbackController, which
    // validates, rate limits, and sends like App\Livewire\Help::submit() and returns the toast to show.
    import Reicon from '@/components/ui/Reicon.svelte';
    import { type ToastType, toast } from '@/lib/toast';

    type FeedbackToast = { type: ToastType; title: string; description: string };

    const uid = $props.id();
    // wire:dirty.class of components/forms/input.blade.php and textarea.blade.php.
    const dirtyClass = '[box-shadow:inset_4px_0_0_#6b16ed,inset_0_0_0_2px_#e5e5e5] dark:[box-shadow:inset_4px_0_0_#fcd452,inset_0_0_0_2px_#242424]';

    let subject = $state('');
    let description = $state('');
    /** The values the server last saw (Livewire compares wire:model fields with them for wire:dirty). */
    let synced = $state({ subject: '', description: '' });
    let submitting = $state(false);
    // The bare isHighlighted attribute of <x-forms.button isHighlighted> that app.css styles.
    const highlighted: Record<string, string> = { isHighlighted: '' };

    async function submit(event: SubmitEvent): Promise<void> {
        event.preventDefault();
        if (submitting) {
            return;
        }
        submitting = true;
        synced = { subject, description };
        const token = document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '';
        let result: FeedbackToast | null = null;
        try {
            const response = await fetch('/shell/feedback', {
                method: 'POST',
                headers: {
                    Accept: 'application/json',
                    'Content-Type': 'application/json',
                    'X-Requested-With': 'XMLHttpRequest',
                    'X-CSRF-TOKEN': token,
                },
                body: JSON.stringify({ subject, description }),
            });
            result = ((await response.json()) as { toast?: FeedbackToast }).toast ?? null;
        } catch {
            result = null;
        } finally {
            submitting = false;
        }
        if (!result) {
            toast('error', 'Feedback could not be sent.', 'Please try again later or contact us on Discord.');
            return;
        }
        toast(result.type, result.title, result.description);
        if (result.type === 'success') {
            subject = '';
            description = '';
            synced = { subject: '', description: '' };
        }
    }
</script>

<div class="flex w-full flex-col gap-4">
    <div class="flex items-start gap-3 rounded-lg bg-neutral-100 px-3 py-2.5 text-sm text-neutral-600 dark:bg-white/[0.04] dark:text-fg-dim">
        <div class="flex size-8 shrink-0 items-center justify-center rounded-lg bg-white text-neutral-500 shadow-[0_0_0_1px_var(--coollabs-hairline)] dark:bg-raised dark:text-fg-dim">
            <Reicon name="feedback" class="size-4" />
        </div>
        <div class="min-w-0">
            <p class="font-medium text-black dark:text-fg">Tell us what you need</p>
            <p class="mt-0.5 text-xs leading-5">Share a problem, question, or idea. Include enough context for us to
                understand what happened.</p>
        </div>
    </div>

    <form onsubmit={submit} class="flex flex-col gap-4">
        <div class="w-full">
            <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                <label for="subject-{uid}" class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="subject-{uid}-label">Subject</span>
                    <span class="text-helper">*</span>
                </label>
            </div>
            <input autocomplete="off" class={['input', subject !== synced.subject && dirtyClass]} placeholder="A short summary of your feedback"
                required bind:value={subject} disabled={submitting} readonly={submitting} type="text"
                id="subject-{uid}" aria-labelledby="subject-{uid}-label" name="subject" />
        </div>
        <div class="flex-1 form-control">
            <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
                <label for="description-{uid}" class="mb-0! flex items-center gap-1 text-sm font-medium leading-4"><span id="description-{uid}-label">Details</span>
                    <span class="text-helper">*</span>
                </label>
            </div>
            <textarea minlength="10" maxlength="1000" placeholder="What were you trying to do, what happened, and what would you like to see instead?"
                class={['input scrollbar font-sans', description !== synced.description && dirtyClass]} rows="8" bind:value={description}
                readonly={submitting} required id="description-{uid}" aria-labelledby="description-{uid}-label" name="description"></textarea>
        </div>

        <div class="flex flex-col-reverse items-stretch justify-between gap-3 border-t border-neutral-200 pt-4 sm:flex-row sm:items-center dark:border-white/[0.06]">
            <p class="text-xs text-neutral-500 dark:text-fg-faint">Replies are sent to your account email.</p>
            <button {...highlighted} class="button justify-center sm:min-w-28" type="submit" disabled={submitting}>
                Send feedback
            </button>
        </div>
    </form>
</div>
