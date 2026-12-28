<script lang="ts">
    // The buttons and the hint of a picture that the browser crops and compresses before the upload (the Alpine
    // prepareAvatar() and prepareIcon() of the Blade views).
    import { router } from '@inertiajs/svelte';
    import type { FormDataConvertible } from '@inertiajs/core';
    import Button from '@/components/ui/Button.svelte';
    import { squareAvatar } from './avatar';

    let { url, field, fileName, data = {}, hint, hasImage, onremove }: {
        url: string;
        /** The request field of the picture. */
        field: string;
        fileName: string;
        data?: Record<string, FormDataConvertible>;
        hint: string;
        hasImage: boolean;
        onremove: () => void;
    } = $props();

    let input = $state<HTMLInputElement>();
    let processing = $state(false);
    let uploadError = $state<string | null>(null);

    async function upload(event: Event & { currentTarget: HTMLInputElement }): Promise<void> {
        const target = event.currentTarget;
        const file = target.files?.[0];
        if (!file) {
            return;
        }
        processing = true;
        uploadError = null;
        try {
            const compressed = await squareAvatar(file, fileName);
            router.post(url, { ...data, [field]: compressed }, {
                forceFormData: true,
                preserveScroll: true,
                preserveState: true,
                onError: () => (uploadError = 'The image could not be uploaded.'),
                onNetworkError: () => {
                    uploadError = 'The image could not be uploaded.';
                },
                onFinish: () => (processing = false),
            });
        } catch {
            processing = false;
            uploadError = 'The image could not be processed in this browser.';
        }
        target.value = '';
    }
</script>

<div class="flex min-w-0 flex-1 flex-col gap-2">
    <div class="flex flex-wrap gap-2">
        <input bind:this={input} type="file" onchange={upload} accept="image/jpeg,image/png,image/webp" class="hidden">
        <Button onclick={() => input?.click()} disabled={processing}>
            <span>{processing ? 'Uploading…' : 'Browse…'}</span>
        </Button>
        {#if hasImage}
            <Button onclick={onremove} disabled={processing} isError>Remove</Button>
        {/if}
    </div>
    <p class="text-xs text-neutral-500 dark:text-fg-dim">{hint}</p>
    {#if uploadError}
        <p class="text-xs text-red-500">{uploadError}</p>
    {/if}
</div>
