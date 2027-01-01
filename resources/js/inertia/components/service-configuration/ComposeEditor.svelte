<script lang="ts" module>
    export type ServiceCompose = {
        raw: string | null;
        /** The generated Compose file with the locked (shown once) values redacted. */
        generated: string | null;
        isContainerLabelEscapeEnabled: boolean;
        /** Validate: only Compose files that are not from a service template. */
        canValidate: boolean;
    };
</script>
<script lang="ts">
    // The "Edit Compose file" dialog of livewire/project/service/stack-form.blade.php with the body of
    // livewire/project/service/edit-compose.blade.php (Livewire EditCompose). Save changes sends the edited file with
    // the form of the General section (StackForm::saveCompose()), see `onsave`.
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import LoadingOnButton from '@/components/ui/LoadingOnButton.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import Textarea from '@/components/ui/Textarea.svelte';
    import { sectionRequest } from '@/components/resource/section';
    import { onPropReload } from '@/lib/propReload';

    let { compose, urls, onsave }: {
        compose: ServiceCompose;
        urls: { validateCompose: string; labelEscape: string };
        /** Saves the form with this Compose file. Resolves when the request is done. */
        onsave: (raw: string) => Promise<unknown>;
    } = $props();

    // svelte-ignore state_referenced_locally
    let raw = $state(compose.raw ?? '');
    // svelte-ignore state_referenced_locally
    let escapeLabels = $state(compose.isContainerLabelEscapeEnabled);
    let open = $state(false);
    let preview = $state(false);
    let showNormalTextarea = $state(false);
    let validating = $state(false);
    let saving = $state(false);

    // EditCompose::refreshEnvs(): a save reloads the props, and the editor shows the saved file.
    let lastRaw = compose.raw;
    $effect(() => {
        if (compose.raw !== lastRaw) {
            lastRaw = compose.raw;
            raw = compose.raw ?? '';
        }
    });
    onPropReload('sectionProps', () => (escapeLabels = compose.isContainerLabelEscapeEnabled));

    async function validate(): Promise<void> {
        validating = true;
        await sectionRequest(urls.validateCompose, { dockerComposeRaw: raw }, { reload: [] });
        validating = false;
    }

    async function save(): Promise<void> {
        saving = true;
        await onsave(raw);
        saving = false;
    }

    async function saveEscape(checked: boolean): Promise<void> {
        escapeLabels = checked;
        await sectionRequest(urls.labelEscape, { isContainerLabelEscapeEnabled: checked }, { reload: [] });
    }
</script>

<ModalInput buttonTitle="Edit Compose file" title="Docker Compose" closeOutside={false} isLarge bind:open>
    {#snippet footer()}
        <div class="flex flex-wrap items-center justify-end gap-2">
            <Button onclick={() => (preview = !preview)}>
                <Reicon name="eye" class="size-3.5" />
                <span>{preview ? 'Back to source Compose' : 'Preview generated Compose'}</span>
            </Button>
            {#if compose.canValidate}
                <Button onclick={validate} disabled={validating}>
                    {#if validating}<LoadingOnButton />{/if}
                    Validate
                </Button>
            {/if}
            <Button onclick={save} disabled={saving} isHighlighted>
                {#if saving}<LoadingOnButton />{/if}
                Save changes
            </Button>
        </div>
    {/snippet}

    <div class="flex min-h-0 flex-col gap-3">
        <Callout type="info" title="Volume names">
            Volume names are prefixed with the service UUID when you save to prevent collisions.
        </Callout>

        <div class="compose-editor-container min-h-[24rem] overflow-hidden rounded-lg border border-neutral-200 bg-white dark:border-white/[0.10] dark:bg-[#0b0b0c]"
            style="--editor-height: clamp(24rem, calc(100dvh - 25rem), 48rem)">
            {#if !preview}
                <div class="font-mono">
                    {#if showNormalTextarea}
                        <Textarea id="dockerComposeRaw" class="min-h-[24rem] font-mono h-(--editor-height)" bind:value={raw} />
                    {:else}
                        <Textarea id="dockerComposeRaw" allowTab useMonacoEditor monacoEditorLanguage="yaml" bind:value={raw} />
                    {/if}
                </div>
            {:else}
                <div class="font-mono">
                    <Textarea id="dockerCompose" class="min-h-[24rem] font-mono h-(--editor-height)" readonly value={compose.generated ?? ''} />
                </div>
            {/if}
        </div>

        <div class="flex flex-col items-stretch gap-2 rounded-lg border border-neutral-200 bg-neutral-50 p-1 sm:flex-row sm:flex-wrap sm:items-center dark:border-white/[0.08] dark:bg-white/[0.05]">
            <Checkbox id="isContainerLabelEscapeEnabled" label="Escape special characters in labels"
                helper="By default, $ (and other characters) is escaped. A $ in a label is saved as $$. Turn this off to use environment variables inside labels."
                checked={escapeLabels} onchange={saveEscape} />
            <Checkbox id="showNormalTextarea" label="Use plain-text editor" checked={showNormalTextarea}
                onchange={(checked) => (showNormalTextarea = checked)} />
        </div>
    </div>
</ModalInput>
