<script lang="ts" module>
    export type AccessLevelInfo = { name: string; label: string; description: string; includes: string[] };
    export type AccessRow = { targets: string[]; levels: Record<string, boolean> };
    export type AccessScopeOption = { value: string; label: string; header?: boolean };
    /** The `accessEditor` prop of Team > Members (TeamMemberController::accessEditor()). */
    export type AccessEditorData = {
        isRootTeam: boolean;
        levels: AccessLevelInfo[];
        presets: Record<string, AccessRow>;
        scopeOptions: AccessScopeOption[];
        projectOptions: AccessScopeOption[];
    };
</script>

<script lang="ts">
    // livewire/team/member/access.blade.php (Livewire\Team\Member\Access): the access editor of a member with the
    // `member` role, or of the invite form. The rows stay in the browser until Save; `onsave` sends them and answers
    // the field errors (`grants.<index>.targets` / `.levels`), or null when the editor can close.
    import { tick } from 'svelte';
    import { portal } from '@/lib/portal';
    import Button from '@/components/ui/Button.svelte';
    import Callout from '@/components/ui/Callout.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import ModalInput from '@/components/ui/ModalInput.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';

    type Row = AccessRow & { key: string };

    let {
        editor,
        title,
        subtitle,
        forInvitation,
        initialRows,
        canSave,
        open = $bindable(false),
        onsave,
    }: {
        editor: AccessEditorData;
        title: string;
        subtitle: string;
        forInvitation: boolean;
        initialRows: AccessRow[];
        canSave: boolean;
        open?: boolean;
        onsave: (rows: AccessRow[]) => Promise<Record<string, string[]> | null>;
    } = $props();

    const presetInfo: Record<string, { label: string; description: string }> = {
        viewer: { label: 'Viewer', description: 'Read the whole team.' },
        developer: { label: 'Developer', description: 'Write and deploy in one project.' },
        operator: { label: 'Operator', description: 'Write, deploy, and delete in the whole team.' },
        full: { label: 'All resources', description: 'Every level on all projects and resources.' },
    };
    const presetCard = 'flex w-full flex-col items-start gap-0.5 rounded-lg border px-3 py-2 text-left transition-colors';
    const presetIdle = 'border-neutral-200 hover:bg-neutral-100/80 dark:border-white/[0.08] dark:hover:bg-white/[0.035]';
    const presetActive = 'border-coollabs bg-coollabs/5 dark:border-brand-light/60 dark:bg-brand/10';

    const newKey = (): string => Math.random().toString(36).slice(2, 12);
    // svelte-ignore state_referenced_locally (the editor opens with the stored rows, like Access::openFor())
    let rows = $state<Row[]>(initialRows.map((row) => ({ key: newKey(), targets: [...row.targets], levels: { ...row.levels } })));
    let errors = $state<Record<string, string[]>>({});
    let saving = $state(false);

    function row(targets: string[], levels: string[]): Row {
        return { key: newKey(), targets, levels: Object.fromEntries(editor.levels.map((level) => [level.name, levels.includes(level.name)])) };
    }
    function checked(source: AccessRow): string[] {
        return editor.levels.filter((level) => source.levels[level.name]).map((level) => level.name).sort();
    }
    function applyPreset(name: string, projectUuid: string | null = null): void {
        const preset = editor.presets[name];
        const targets = preset.targets.map((target) => target.replace('__project__', projectUuid ?? 'null'));
        rows = [row(targets, checked(preset))];
    }
    function addRow(): void {
        rows = [...rows, row([], [])];
    }
    function removeRow(key: string): void {
        rows = rows.filter((candidate) => candidate.key !== key);
    }
    function includedBy(source: Row, name: string): string | null {
        const parent = editor.levels
            .filter((level) => source.levels[level.name])
            .sort((a, b) => b.includes.length - a.includes.length)
            .find((level) => level.name !== name && level.includes.includes(name));
        return parent?.label ?? null;
    }
    const activePreset = $derived.by(() => {
        if (rows.length !== 1 || rows[0].targets.length !== 1) {
            return null;
        }
        const target = String(rows[0].targets[0]);
        const levels = checked(rows[0]).join(',');
        return Object.keys(editor.presets).find((name) => {
            const preset = editor.presets[name];
            const presetTarget = preset.targets[0];
            const sameTarget = presetTarget.startsWith('project:') ? target.startsWith('project:') : target === presetTarget;
            return sameTarget && checked(preset).join(',') === levels;
        }) ?? null;
    });
    const hasWrite = $derived(rows.some((candidate) => candidate.levels.Write || candidate.levels.Root));
    const errorList = $derived(Object.entries(errors).map(([key, messages]) => `Scope ${Number(key.split('.')[1]) + 1}: ${messages[0]}`));

    // The project menu of the Developer preset.
    let developerOpen = $state(false);
    let developerTrigger = $state<HTMLButtonElement>();
    let developerPanel = $state<HTMLDivElement>();
    // @click.outside of the menu, except on its trigger.
    function closeDeveloperOutside(event: MouseEvent): void {
        const target = event.target as Node;
        if (developerOpen && !developerTrigger?.contains(target) && !developerPanel?.contains(target)) {
            developerOpen = false;
        }
    }
    let developerPosition = $state({ top: 0, left: 0 });
    async function toggleDeveloper(): Promise<void> {
        developerOpen = !developerOpen;
        if (developerOpen && developerTrigger) {
            const rect = developerTrigger.getBoundingClientRect();
            developerPosition = { top: rect.bottom + 4, left: rect.left };
            await tick();
        }
    }

    async function save(): Promise<void> {
        saving = true;
        try {
            const result = await onsave(rows.map((candidate) => ({ targets: [...candidate.targets], levels: { ...candidate.levels } })));
            errors = result ?? {};
            if (result === null) {
                open = false;
            }
        } finally {
            saving = false;
        }
    }
</script>

<svelte:window onkeydown={(event) => event.key === 'Escape' && (developerOpen = false)} onclick={closeDeveloperOutside} />

<ModalInput bind:open {title} {subtitle} closeOutside={false}>
    {#snippet content()}<span></span>{/snippet}

    <div class="flex flex-col gap-5 lg:w-3xl">
        <section class="flex flex-col gap-2">
            <div>
                <h4 class="text-[13px] font-medium text-neutral-800 dark:text-fg">Start from a preset</h4>
                <p class="text-[12px] text-neutral-500 dark:text-fg-faint">A preset replaces the scopes below.
                    You can change them after.</p>
            </div>
            <div class="grid grid-cols-1 gap-2 sm:grid-cols-2">
                {#each Object.entries(presetInfo) as [preset, info] (preset)}
                    {#if preset === 'developer'}
                        {#if editor.projectOptions.length > 0}
                            <div>
                                <button type="button" bind:this={developerTrigger}
                                    class={[presetCard, activePreset === 'developer' ? presetActive : presetIdle]}
                                    onclick={toggleDeveloper} aria-haspopup="menu" aria-expanded={developerOpen}>
                                    <span class="flex w-full items-center justify-between gap-2 text-[13px] text-neutral-800 dark:text-fg">
                                        {info.label}
                                        <Reicon name="chevron-down" class="size-3 text-neutral-500 dark:text-fg-faint" />
                                    </span>
                                    <span class="text-[12px] text-neutral-500 dark:text-fg-faint">{info.description}</span>
                                </button>
                                {#if developerOpen}
                                    <div use:portal role="menu" bind:this={developerPanel} style="position: fixed; top: {developerPosition.top}px; left: {developerPosition.left}px;"
                                        class="listbox-panel min-w-48! z-[100]!">
                                        {#each editor.projectOptions as project (project.value)}
                                            <button type="button" class="listbox-option justify-start!"
                                                onclick={() => { applyPreset('developer', project.value.slice('project:'.length)); developerOpen = false; }}>
                                                {project.label}
                                            </button>
                                        {/each}
                                    </div>
                                {/if}
                            </div>
                        {/if}
                    {:else}
                        <button type="button" class={[presetCard, activePreset === preset ? presetActive : presetIdle]}
                            onclick={() => applyPreset(preset)}>
                            <span class="text-[13px] text-neutral-800 dark:text-fg">{info.label}</span>
                            <span class="text-[12px] text-neutral-500 dark:text-fg-faint">{info.description}</span>
                        </button>
                    {/if}
                {/each}
            </div>
        </section>

        <section class="flex flex-col gap-2">
            <div>
                <h4 class="text-[13px] font-medium text-neutral-800 dark:text-fg">Scopes</h4>
                <p class="text-[12px] text-neutral-500 dark:text-fg-faint">Each scope gives levels on the whole
                    team, projects, environments, or resources. Scopes add up.</p>
            </div>

            {#if rows.length === 0}
                <div>
                    <Callout type="warning" title="No access">
                        {forInvitation ? 'The invited member' : 'This member'} will not see any project, environment, or resource in this team.
                    </Callout>
                </div>
            {/if}

            {#if editor.isRootTeam && hasWrite}
                <div>
                    <Callout type="warning" title="Write access can give root on the Coolify host">
                        With write access on a resource that runs on the localhost server, a member can run a
                        privileged container there. That gives root on the server that runs Coolify, and access to
                        the data of all teams. Give write access in the root team only to people that you trust as
                        instance admins.
                    </Callout>
                </div>
            {/if}

            {#if errorList.length > 0}
                <Callout type="danger" title="Check the scopes">
                    {#each errorList as message (message)}
                        <p>{message}</p>
                    {/each}
                </Callout>
            {/if}

            {#each rows as current (current.key)}
                <div class="flex flex-col gap-3 rounded-lg border border-neutral-200 p-3 dark:border-white/[0.08]">
                    <div class="flex items-end gap-2">
                        <div class="min-w-0 flex-1">
                            <Listbox id="member-access-targets" label="Applies to" bind:value={current.targets as (string | number)[]}
                                options={editor.scopeOptions} placeholder="Choose scopes" multiple searchable portal countLabel="resource" />
                        </div>
                        <button type="button" class="icon-button mb-1 shrink-0" title="Remove scope"
                            aria-label="Remove this scope" onclick={() => removeRow(current.key)}>
                            <Reicon name="trash" class="size-3.5" />
                        </button>
                    </div>

                    <div class="grid grid-cols-1 gap-1.5 sm:grid-cols-2">
                        {#each editor.levels as level (level.name)}
                            {@const parent = includedBy(current, level.name)}
                            <label class={['group flex items-start gap-2.5 rounded-md px-2.5 py-2 transition-colors',
                                parent ? 'cursor-not-allowed opacity-60' : 'cursor-pointer hover:bg-neutral-100/80 dark:hover:bg-white/[0.035]']}>
                                <span class="relative mt-0.5 flex size-[18px] shrink-0">
                                    <input type="checkbox"
                                        checked={parent !== null || current.levels[level.name]}
                                        onchange={(event) => (current.levels[level.name] = event.currentTarget.checked)}
                                        disabled={parent !== null}
                                        class="peer absolute inset-0 z-10 m-0 h-full w-full cursor-pointer appearance-none opacity-0 disabled:cursor-not-allowed" />
                                    <span
                                        class="pointer-events-none absolute inset-0 rounded-[5px] border border-neutral-300 bg-white transition-colors peer-checked:border-coollabs peer-checked:bg-coollabs peer-focus-visible:ring-2 peer-focus-visible:ring-coollabs/25 dark:border-white/[0.14] dark:bg-white/[0.045] dark:peer-checked:border-brand dark:peer-checked:bg-brand"></span>
                                    <svg class="pointer-events-none absolute inset-0 m-auto size-3 text-white opacity-0 peer-checked:opacity-100"
                                        viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                        <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor" stroke-width="1.8"
                                            stroke-linecap="round" stroke-linejoin="round" />
                                    </svg>
                                </span>
                                <span class="flex min-w-0 flex-col">
                                    <span class="text-[13px] text-neutral-800 dark:text-fg">{level.label}</span>
                                    <span class="text-[12px] text-neutral-500 dark:text-fg-faint">{parent ? `Included in ${parent}.` : level.description}</span>
                                </span>
                            </label>
                        {/each}
                    </div>
                </div>
            {/each}

            <div>
                <button type="button" class="button h-7! px-2.5! text-[11px]!" onclick={addRow}>
                    <Reicon name="plus" class="size-3" />
                    Add scope
                </button>
            </div>
        </section>
    </div>

    {#snippet footer()}
        <Button onclick={() => (open = false)}>Cancel</Button>
        <Button isHighlighted onclick={save} loading={saving} authDisabled={!canSave} disabled={!canSave}>Save</Button>
    {/snippet}
</ModalInput>
