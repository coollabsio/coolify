<script lang="ts" module>
    import type { ListboxOption } from '@/components/ui/Listbox.svelte';

    /** The fields of an ApiTokenForm (Livewire\Forms\ApiTokenForm). */
    export type ApiTokenFormValues = {
        description: string;
        expiresInDays: string;
        permissions: string[];
        scopeMode: 'team' | 'selected';
        selectedScopes: string[];
    };

    export type ApiTokenCanUse = { root: boolean; write: boolean; deploy: boolean; terminal: boolean; sensitive: boolean; delete: boolean; teamScope: boolean };

    export type ScopeOption = ListboxOption & { parents?: string[] };
</script>

<script lang="ts">
    // livewire/security/partials/api-token-fields.blade.php: the fields of the create and the edit form. The
    // permission rules of Livewire ApiTokenForm::updatedPermissions() apply on each toggle; the server checks the
    // access again on save.
    import Checkbox from '@/components/ui/Checkbox.svelte';
    import Helper from '@/components/ui/Helper.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { clickOutside } from '@/lib/shell.svelte';
    import { toast } from '@/lib/toast';

    let { values = $bindable(), idPrefix, expiryOptions, scopeOptions, scopeLabels, canUse }: {
        values: ApiTokenFormValues;
        /** 'form', 'editForm', or 'publisherForm', like the Livewire property (the ids of the fields). */
        idPrefix: string;
        /** null hides the expiry field (a trusted publisher). */
        expiryOptions: ListboxOption[] | null;
        scopeOptions: ScopeOption[];
        scopeLabels: Record<string, string>;
        canUse: ApiTokenCanUse;
    } = $props();

    const isRoot = $derived(values.permissions.includes('root'));
    const summary = $derived([...values.permissions].sort()
        .map((permission) => permission.split(':').map((word) => word.charAt(0).toUpperCase() + word.slice(1)).join(' '))
        .join(', '));

    const permissionRows = $derived([
        { value: 'root', id: 'permission-root', label: 'Root', helper: 'Full access to every API operation.', disabled: !canUse.root },
        { value: 'write', id: 'permission-write', label: 'Write', helper: 'Create and update resources.', disabled: isRoot || !canUse.write },
        { value: 'delete', id: 'permission-delete', label: 'Delete', helper: 'Delete resources and their settings (every DELETE request).', disabled: isRoot || !canUse.delete },
        { value: 'deploy', id: 'permission-deploy', label: 'Deploy', helper: 'Deploy, start, stop, and restart resources. With Write, also apply changes that run on servers immediately, such as scheduled tasks, proxy configuration, and imports.', disabled: isRoot || !canUse.deploy },
        { value: 'terminal', id: 'permission-terminal', label: 'Terminal', helper: 'Run one-shot commands on servers and in application containers. Cannot be combined with other permissions, and always expires after at most 90 days.', disabled: isRoot || !canUse.terminal },
        { value: 'read', id: 'permission-read', label: 'Read', helper: 'Read non-sensitive resource data.', disabled: isRoot },
        { value: 'read:sensitive', id: 'permission-read-sensitive', label: 'Read sensitive data', helper: 'Include secrets, logs, passwords, and Compose content.', disabled: isRoot || !canUse.sensitive },
    ]);

    // Livewire ApiTokenForm::updatedPermissions().
    function togglePermission(permission: string, checked: boolean): void {
        let next = checked ? [...values.permissions, permission] : values.permissions.filter((value) => value !== permission);
        const refused: Record<string, [boolean, string, string[]]> = {
            root: [canUse.root, 'root', ['root']],
            write: [canUse.write, 'write', ['write', 'write:sensitive']],
            'write:sensitive': [canUse.write, 'write', ['write', 'write:sensitive']],
            deploy: [canUse.deploy, 'deploy', ['deploy']],
            terminal: [canUse.terminal, 'terminal', ['terminal']],
            'read:sensitive': [canUse.sensitive, 'read:sensitive', ['read:sensitive']],
            delete: [canUse.delete, 'delete', ['delete']],
        };
        const rule = refused[permission];
        if (rule && !rule[0]) {
            toast('error', 'Error', `You do not have permission to use ${rule[1]} permissions.`);
            values.permissions = next.filter((value) => !rule[2].includes(value));
            return;
        }
        if (permission === 'root' && next.includes('root')) {
            next = ['root'];
        } else if (permission === 'terminal' && next.includes('terminal')) {
            next = ['terminal'];
        } else if (next.includes('terminal') && next.includes(permission)) {
            next = [permission];
        } else if (permission === 'read:sensitive' && checked && !next.includes('read')) {
            next.push('read');
        } else if (next.length === 0) {
            next = ['read'];
        }
        values.permissions = next;
    }

    // The fixed panel escapes the scrolling modal body, so it is not cut off.
    let permissionsOpen = $state(false);
    let trigger = $state<HTMLButtonElement>();
    let panel = $state<HTMLDivElement>();
    let panelStyle = $state('');

    function positionPanel(): void {
        if (!trigger || !panel) {
            return;
        }
        const gap = 4;
        const edge = 12;
        const triggerRect = trigger.getBoundingClientRect();
        const panelHeight = Math.min(panel.scrollHeight, 256);
        const fitsBelow = window.innerHeight - triggerRect.bottom - gap >= panelHeight;
        const top = fitsBelow ? triggerRect.bottom + gap : Math.max(edge, triggerRect.top - gap - panelHeight);
        panelStyle = `position: fixed; z-index: 9999; top: ${top}px; left: ${triggerRect.left}px; width: ${triggerRect.width}px; min-width: ${triggerRect.width}px; max-width: ${triggerRect.width}px;`;
    }

    $effect(() => {
        if (permissionsOpen && panel) {
            positionPanel();
        }
    });

    // A selected project already covers its environments and resources, and a selected environment its resources.
    const parentsOf = $derived(Object.fromEntries(scopeOptions.map((option) => [String(option.value), option.parents ?? []])));
    const coveredBy = (value: string, selected: string[]): string | undefined => (parentsOf[value] ?? []).find((parent) => selected.includes(parent));
    const coveredOptions = $derived(scopeOptions.map((option) => {
        const parent = option.header ? undefined : coveredBy(String(option.value), values.selectedScopes);
        return parent ? { ...option, disabled: true, description: `Included in ${scopeLabels[parent]}` } : { ...option, description: null };
    }));

    function scopesChanged(next: unknown): void {
        const selected = (Array.isArray(next) ? next : []).map(String);
        values.selectedScopes = selected.filter((value) => !coveredBy(value, selected));
    }

    const types = ['project', 'environment', 'resource'];
    const sorted = $derived([...values.selectedScopes].sort((a, b) =>
        types.indexOf(a.split(':')[0]) - types.indexOf(b.split(':')[0])
        || (scopeLabels[a] ?? a).localeCompare(scopeLabels[b] ?? b)));
</script>

<svelte:window onresize={() => permissionsOpen && positionPanel()} onscrollcapture={() => permissionsOpen && positionPanel()}
    onkeydown={(event) => event.key === 'Escape' && (permissionsOpen = false)} />

<div class="grid gap-4 lg:grid-cols-2">
    <Input required id="{idPrefix}.description" label="Description" placeholder="CI deployment token"
        bind:value={values.description} />
    {#if expiryOptions !== null}
        <Listbox id="{idPrefix}.expiresInDays" label="Expires in" options={expiryOptions} bind:value={values.expiresInDays} />
    {/if}
</div>

<div class="mt-4 border-t border-neutral-200 pt-3 dark:border-white/[0.08]">
    <div class="mb-2 flex items-center gap-2">
        <h4 class="text-[12px] font-semibold text-black dark:text-fg">Permissions</h4>
        <Helper helper="Only grant the abilities this token needs." />
    </div>
    <div class="relative" use:clickOutside={() => (permissionsOpen = false)}>
        <button type="button" bind:this={trigger} class="listbox-trigger" onclick={() => (permissionsOpen = !permissionsOpen)}
            aria-haspopup="listbox" aria-expanded={permissionsOpen}>
            <span class="truncate">{'Selected permissions: ' + summary}</span>
            <Reicon name="chevron-down" class="size-3.5 shrink-0 opacity-60" />
        </button>

        {#if permissionsOpen}
            <div bind:this={panel} class="listbox-panel" style={panelStyle || 'position: fixed; z-index: 9999'} role="listbox">
                {#each permissionRows as row (row.value)}
                    <div class="listbox-option p-0!">
                        <Checkbox id={row.id} label={row.label} fullWidth domValue={row.value} helper={row.helper} disabled={row.disabled}
                            checked={values.permissions.includes(row.value)} onchange={(checked) => togglePermission(row.value, checked)} />
                    </div>
                {/each}
            </div>
        {/if}
    </div>
</div>

<div class="mt-4 border-t border-neutral-200 pt-3 dark:border-white/[0.08]">
    <div class="mb-2 flex items-center gap-2">
        <h4 class="text-[12px] font-semibold text-black dark:text-fg">Access</h4>
        <Helper helper="A limited token sees only the selected projects, environments, and resources. A selected server gives access to the server endpoints of that server (not to create, delete, or transfer it). A limited token cannot use other team-level endpoints such as keys or notifications." />
    </div>
    <div class="grid gap-4 lg:grid-cols-2">
        <Listbox id="{idPrefix}.scopeMode" label="Resources" bind:value={values.scopeMode} options={[
            { value: 'team', label: 'All resources in the team', disabled: !canUse.teamScope },
            { value: 'selected', label: 'Selected projects, environments, resources, or servers' },
        ]} />
        <div class="min-w-0">
            <Listbox id="{idPrefix}.selectedScopes" label="Selected" multiple searchable portal={false} countLabel="resource"
                disabled={values.scopeMode !== 'selected'}
                placeholder="Choose projects, environments, resources, or servers"
                emptyText="No projects, resources, or servers available."
                options={coveredOptions} value={values.selectedScopes} onchange={scopesChanged} />
        </div>
    </div>
    {#if values.scopeMode === 'selected' && sorted.length > 0}
        <div class="mt-3 divide-y divide-neutral-200 rounded-md border border-neutral-200 dark:divide-white/[0.06] dark:border-white/[0.08]">
            {#each sorted as scope (scope)}
                <div class="flex min-h-8 items-center gap-3 py-1 pl-3 pr-1.5 text-[12px]">
                    <span class="w-20 shrink-0 text-[11px] capitalize text-neutral-500 dark:text-fg-dim">{scope.split(':')[0]}</span>
                    <span class="min-w-0 flex-1 truncate text-black dark:text-fg">{scopeLabels[scope] ?? scope}</span>
                    <button type="button" class="icon-button shrink-0" title="Remove"
                        aria-label={'Remove ' + (scopeLabels[scope] ?? scope)}
                        onclick={() => (values.selectedScopes = values.selectedScopes.filter((value) => value !== scope))}>
                        <Reicon name="x" class="size-3.5" />
                    </button>
                </div>
            {/each}
        </div>
    {/if}
</div>
