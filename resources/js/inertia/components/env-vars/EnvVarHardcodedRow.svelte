<script lang="ts">
    // livewire/project/shared/environment-variable/show-hardcoded.blade.php (Livewire ShowHardcoded): a variable that
    // Docker Compose defines or derives, as a read-only table row with the "Environment variable details" dialog.
    //
    // Props:
    //   env                  EnvVarHardcodedRowData (types.ts); value is null for users without `viewSensitive`
    //   scopeLabel           'Production' | 'Preview' (the type cell)
    //   showEnvironmentType  render the type cell
    //   onfocusreference(key) a click on a referenced variable of a derived value (focus-compose-environment-variable)
    //   selectable           the table has the selection column: an empty cell (these rows cannot be selected)
    import Callout from '@/components/ui/Callout.svelte';
    import CopyButton from '@/components/ui/CopyButton.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Input from '@/components/ui/Input.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { submitJson } from '@/lib/http';
    import FlagCell from './FlagCell.svelte';
    import type { EnvVarHardcodedRowData } from './types';

    let { env, scopeLabel, showEnvironmentType = true, onfocusreference, selectable = false }: {
        env: EnvVarHardcodedRowData;
        scopeLabel: string;
        showEnvironmentType?: boolean;
        onfocusreference?: (key: string) => void;
        selectable?: boolean;
    } = $props();

    let open = $state(false);
    const composeLabel = $derived(env.composeType === 'derived' ? 'Derived in Compose' : 'Defined in Compose');

    async function copyValue(): Promise<string | null> {
        const result = await submitJson<{ value: string | null }>(env.copyUrl, {}, { quiet: true });
        return result.body?.value ?? null;
    }

</script>

<div class="env-table-item" data-env-key={env.key}>
    <div class={['data-table-row env-table-grid', !showEnvironmentType && 'env-table-grid-no-type', selectable && 'env-table-grid-selectable']}>
        {#if selectable}
            <span></span>
        {/if}
        <div class="flex min-w-0 items-center gap-2">
            <button type="button" data-env-name-trigger title={env.key} onclick={() => (open = true)}
                class="env-key-label min-w-0 truncate text-left font-mono text-[13px] text-black dark:text-fg">
                {env.key}
            </button>
            {#if env.comment}
                <Helper helper={env.comment} />
            {/if}
            {#if env.serviceName}
                <span class="table-badge shrink-0" title="{composeLabel} for {env.serviceName}">{env.serviceName}</span>
            {/if}
        </div>
        <FlagCell on class="env-managed-desktop" />
        {#if showEnvironmentType}
            <div class="env-type-desktop text-[13px] text-neutral-500 dark:text-fg-dim">{scopeLabel}</div>
        {/if}
        <FlagCell on={false} />
        <FlagCell on={false} />
        <FlagCell on={false} />
        <FlagCell on={false} />
        <div class="flex items-center justify-end gap-0.5 justify-self-end">
            {#if !env.isValueHidden}
                <CopyButton value={copyValue} label="Copy value" />
            {/if}
            <ModalInput bind:open title="Environment variable details" closeOutside={false}>
                {#snippet content()}
                    <button type="button" data-env-settings-trigger class="icon-button shrink-0" title="View environment variable"
                        aria-label="View environment variable">
                        <Reicon name="settings" class="size-3.5" />
                    </button>
                {/snippet}
                {#if open}
                    <div class="flex w-full flex-col gap-4">
                        <Input label="Name" value={env.key} readonly />
                        {#if env.isValueHidden}
                            <div class="w-full">
                                <label for="hardcoded-{env.id}-hidden-value" class="mb-1 flex items-center gap-1 text-sm font-medium">Value</label>
                                <input id="hardcoded-{env.id}-hidden-value" disabled type="text" value="Hidden (only admins can view)"
                                    class="input w-full italic !text-neutral-500 dark:!text-neutral-500" />
                            </div>
                        {:else}
                            <Input label="Value" value={env.value ?? ''} readonly />
                        {/if}
                        {#if env.comment}
                            <Input label="Comment" value={env.comment} readonly />
                        {/if}
                        <Callout type="info" title={composeLabel}>
                            {#if env.composeType === 'derived'}
                                This value is derived from
                                {#each env.references as reference, index (reference)}
                                    <button type="button" data-compose-reference class="font-mono underline underline-offset-2"
                                        onclick={() => { open = false; onfocusreference?.(reference); }}>{reference}</button>{index === env.references.length - 1 ? '' : ','}
                                {/each}.
                                Edit those variables or update the Compose file.
                            {:else}
                                This value is defined directly in Docker Compose. Update it in the Compose file.
                            {/if}
                        </Callout>
                    </div>
                {/if}
            </ModalInput>
        </div>
    </div>
</div>
