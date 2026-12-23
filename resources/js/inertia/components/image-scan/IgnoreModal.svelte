<script lang="ts">
    // livewire/image-scan/partials/ignore-modal.blade.php: one modal for every Ignore button. Call open(target) to
    // show it. Props: canIgnoreForTeam (offers "All team resources"), onsubmit(values) resolves true when the
    // ignore was saved (the modal closes); otherwise the modal stays open so the input can be fixed.
    import Button from '@/components/ui/Button.svelte';
    import Highlighted from '@/components/ui/Highlighted.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import type { IgnoreTarget, IgnoreValues } from './types';

    let { canIgnoreForTeam = false, onsubmit }: {
        canIgnoreForTeam?: boolean;
        onsubmit: (values: IgnoreValues) => Promise<boolean>;
    } = $props();

    let isOpen = $state(false);
    let target = $state<IgnoreTarget>({ target: '', kind: 'vulnerability', owner: null, neverAllowed: true });
    let scope = $state<string | number | null>('resource');
    let expires = $state<string | number | null>('90');
    let reason = $state('');
    let saving = $state(false);

    export function open(detail: IgnoreTarget): void {
        target = { ...detail, neverAllowed: detail.neverAllowed !== false };
        scope = 'resource';
        expires = '90';
        reason = '';
        isOpen = true;
    }

    const scopeOptions = $derived([
        { value: 'resource', label: 'This resource' },
        ...(canIgnoreForTeam ? [{ value: 'team', label: 'All team resources' }] : []),
    ]);
    const expiresOptions = $derived([
        { value: '30', label: '30 days' },
        { value: '90', label: '90 days' },
        ...(target.neverAllowed ? [{ value: 'never', label: 'Never' }] : []),
    ]);

    async function submit(event?: SubmitEvent): Promise<void> {
        event?.preventDefault();
        if (saving || reason.trim() === '') {
            return;
        }
        saving = true;
        try {
            if (await onsubmit({ ...target, scope: String(scope), expires: String(expires), reason })) {
                isOpen = false;
            }
        } finally {
            saving = false;
        }
    }
</script>

<div class="hidden">
    <ModalInput title={target.kind === 'package' ? 'Ignore package' : 'Ignore finding'} bind:open={isOpen}>
        {#snippet content()}{/snippet}
        <form class="flex flex-col gap-4" onsubmit={submit}>
            <p class="break-all font-mono text-[12px] text-neutral-600 dark:text-fg-dim">{target.target}</p>
            <div class="flex-1 form-control">
                <label for="image-scan-ignore-reason" class="mb-1.5 flex items-center gap-1 text-sm font-medium leading-4">
                    Reason <Highlighted text="*" />
                </label>
                <textarea id="image-scan-ignore-reason" bind:value={reason} rows="3" maxlength="500" required
                    class="input scrollbar" placeholder="Why this does not affect the app"></textarea>
            </div>
            <div class="grid gap-4 sm:grid-cols-2">
                <Listbox id="image-scan-ignore-scope" label="Scope" bind:value={scope} options={scopeOptions} />
                {#key target.neverAllowed}
                    <Listbox id="image-scan-ignore-expires" label="Expires" bind:value={expires} options={expiresOptions}
                        helper={target.neverAllowed ? null : 'Attackers are using or are likely to use this problem, so its ignore expires.'} />
                {/key}
            </div>
        </form>
        {#snippet footer()}
            <Button class="normal-case!" onclick={() => (isOpen = false)}>Cancel</Button>
            <Button class="normal-case!" isHighlighted onclick={() => submit()} disabled={saving || reason.trim() === ''}>Ignore</Button>
        {/snippet}
    </ModalInput>
</div>
