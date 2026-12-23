<script lang="ts" module>
    export type PrivateKeyRotation = {
        rows: { uuid: string; name: string; status: string | null; message: string | null; reachable: boolean; transferred: boolean }[];
        hasServers: boolean;
        usedByOthers: boolean;
        hasState: boolean;
        failed: boolean;
        error: string | null;
        newKeyName: string | null;
        isRunning: boolean;
    };
</script>

<script lang="ts">
    // livewire/security/private-key/rotate.blade.php (Livewire\Security\PrivateKey\Rotate). The editor fetches the
    // state again every 3 seconds while a rotation runs (wire:poll.3s).
    import Button from '@/components/ui/Button.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import StatusBadge from '@/components/ui/StatusBadge.svelte';
    import { postAction } from './api';

    let { rotation, rotateUrl, canDelete, keyType: initialKeyType = 'ed25519', onstarted, ondeleteoldkey }: {
        rotation: PrivateKeyRotation;
        rotateUrl: string;
        canDelete: boolean;
        /** The key type chosen when the dialog opens (the post quantum readiness section chooses ML-DSA). */
        keyType?: string;
        /** After a started rotation: the editor fetches the state again. */
        onstarted: () => void;
        /** "Delete old key": opens the delete confirmation of the editor. */
        ondeleteoldkey: () => void;
    } = $props();

    let open = $state(false);
    // svelte-ignore state_referenced_locally
    let keyType = $state(initialKeyType);
    let starting = $state(false);

    async function rotate(): Promise<void> {
        starting = true;
        try {
            await postAction(rotateUrl, { keyType });
            onstarted();
        } catch {
            // The error toast is shown.
        } finally {
            starting = false;
        }
    }
</script>

<div>
    {#if rotation.hasServers || rotation.isRunning || open || rotation.hasState}
        <ModalInput title="Rotate key" buttonTitle={rotation.hasServers || rotation.isRunning ? 'Rotate key' : 'Rotation result'} bind:open
            subtitle="Move the servers to a new key. Servers that fail stay on this key.">
            <div class="flex flex-col gap-3 text-sm">
                <ul class="flex flex-col divide-y divide-neutral-200 dark:divide-white/[0.06]">
                    {#each rotation.rows as row (row.uuid)}
                        <li class="flex flex-col gap-0.5 py-2">
                            <span class="flex items-center gap-2">
                                <span>{row.name}</span>
                                <span class="ml-auto">
                                    {#if row.status === 'moved' || row.status === 'moved_old_pending'}
                                        <StatusBadge size="sm" label="Moved" type="success" />
                                    {:else if row.status === 'moved_old_not_removed'}
                                        <StatusBadge size="sm" label="Moved" type="warning" />
                                    {:else if row.status === 'failed'}
                                        <StatusBadge size="sm" label="Failed" type="error" />
                                    {:else if row.status === 'old_key_not_found'}
                                        <StatusBadge size="sm" label="Old key not found" type="error" />
                                    {:else if row.status === 'unreachable'}
                                        <StatusBadge size="sm" label="Unreachable" type="error" />
                                    {:else if row.status === 'unsupported'}
                                        <StatusBadge size="sm" label="OpenSSH too old" type="warning" />
                                    {:else if row.status === 'skipped'}
                                        <StatusBadge size="sm" label="Transferred" type="warning" />
                                    {:else if row.transferred}
                                        <StatusBadge size="sm" label="Transferred" type="warning" />
                                    {:else if rotation.isRunning}
                                        <StatusBadge size="sm" label="Waiting" pulse />
                                    {:else if !row.reachable}
                                        <StatusBadge size="sm" label="Not reachable" type="warning" />
                                    {/if}
                                </span>
                            </span>
                            {#if row.status !== null && row.status !== 'moved'}
                                <span class="text-xs text-neutral-500 dark:text-fg-dim">{row.message ?? ''}</span>
                            {:else if row.status === null && row.transferred}
                                <span class="text-xs text-neutral-500 dark:text-fg-dim">Another Coolify instance manages this server now.</span>
                            {/if}
                        </li>
                    {/each}
                </ul>

                {#if !rotation.hasState}
                    <p class="text-xs text-neutral-500 dark:text-fg-dim">Rotation progress and logs will appear here.</p>
                {/if}
                {#if rotation.hasServers && !rotation.isRunning && !rotation.newKeyName}
                    <Listbox id="keyType" label="New key type" bind:value={keyType} options={[
                        { value: 'ed25519', label: 'Ed25519', description: 'Works on every server. Classical.' },
                        { value: 'rsa', label: 'RSA 4096', description: 'For hosts that do not accept Ed25519, for example FIPS hosts. Classical.' },
                        { value: 'mldsa44-ed25519', label: 'ML-DSA-44 + Ed25519', description: 'Post quantum hybrid. Servers need OpenSSH 10.6 or newer, other servers stay on the old key. macOS ssh, Termius, PuTTY, and GitHub cannot use it yet.' },
                    ]} />
                {/if}
                {#if rotation.failed}
                    <p class="text-xs text-red-500">{rotation.error ?? ''}</p>
                {/if}
                {#if rotation.newKeyName}
                    <p class="text-xs text-neutral-500 dark:text-fg-dim">
                        New key:
                        <span class="font-medium">{rotation.newKeyName}</span>
                    </p>
                {/if}
                {#if rotation.usedByOthers}
                    <p class="text-xs text-neutral-500 dark:text-fg-dim">Applications and Git sources stay on this key.</p>
                {:else if !rotation.isRunning && !rotation.hasServers}
                    <p class="text-xs text-neutral-500 dark:text-fg-dim">Nothing uses this key now. You can delete it.</p>
                {/if}
                <div class="flex items-center justify-end gap-2 border-t border-neutral-200 pt-4 dark:border-white/[0.08]">
                    {#if !rotation.isRunning && !rotation.hasServers && !rotation.usedByOthers && canDelete}
                        <Button isError onclick={() => { open = false; ondeleteoldkey(); }}>
                            Delete old key
                        </Button>
                    {/if}
                    {#if rotation.hasServers || rotation.isRunning}
                        <Button isHighlighted loading={starting} disabled={rotation.isRunning} onclick={rotate}>
                            {rotation.isRunning ? 'Rotating...' : (rotation.hasState ? 'Rotate again' : 'Rotate key')}
                        </Button>
                    {/if}
                </div>
            </div>
        </ModalInput>
    {/if}
</div>
