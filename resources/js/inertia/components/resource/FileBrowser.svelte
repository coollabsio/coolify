<script lang="ts" module>
    type Urls = Record<'load' | 'list' | 'create' | 'chmod' | 'rename' | 'delete' | 'read' | 'write' | 'upload' | 'download' | 'downloads', string>;

    /** The `files` prop: FileBrowserController::filesProp(). */
    export type FileBrowserProps = {
        containerRunning: boolean;
        maxUploadKilobytes: number;
        /** The save limit of a cluster container, or null. */
        editorLimit: { bytes: number; label: string } | null;
        urls: Urls;
    };
</script>

<script lang="ts">
    // livewire/project/shared/file-browser.blade.php without the heading and the sidebar (Web\Resource\FileBrowserController):
    // browse and manage the files of a running container. The files load in a second request, like wire:init="loadFiles".
    import { keepSvelteUi } from '@/lib/shell.svelte';
    import { untrack } from 'svelte';
    import { sectionRequest } from './section';
    import ExperimentalBadge from '@/components/ui/ExperimentalBadge.svelte';
    import Button from '@/components/ui/Button.svelte';
    import Empty from '@/components/ui/Empty.svelte';
    import Input from '@/components/ui/Input.svelte';
    import Listbox from '@/components/ui/Listbox.svelte';
    import Loading from '@/components/ui/Loading.svelte';
    import Modal from '@/components/ui/Modal.svelte';
    import MonacoEditor from '@/components/ui/MonacoEditor.svelte';
    import Reicon from '@/components/ui/Reicon.svelte';
    import SettingsSection from '@/components/ui/SettingsSection.svelte';
    import Dropdown from '@/components/ui/table/Dropdown.svelte';
    import RowAction from '@/components/ui/table/RowAction.svelte';
    import RowActions from '@/components/ui/table/RowActions.svelte';
    import { toast, type ToastType } from '@/lib/toast';

    type Entry = { name: string; type: string; size: number; mtime: number; perms: string; owner: string; group: string; sizeLabel: string; mtimeLabel: string };
    type State = {
        containerRunning: boolean;
        containers: string[];
        /** Picker labels by container, for a cluster resource. */
        containerLabels: Record<string, string>;
        container: string | null;
        path: string;
        breadcrumbs: { label: string; path: string }[];
        useHelper: boolean;
        shellUnavailable: boolean;
        helperError: string | null;
        entries: Entry[];
    };
    type Answer = { state?: State; loadFailed?: boolean; editor?: { path: string; name: string; content: string; language: string }; redirect?: string; file?: { name: string; content: string }; pending?: string; finished?: { id: string; url: string | null; message: string | null }[] };

    let { files }: { files: FileBrowserProps } = $props();

    const urls = untrack(() => files.urls);
    // FileBrowser::mount(): a stopped resource shows its state at once; a running one loads in a second request.
    let filesLoaded = $state(untrack(() => !files.containerRunning));
    let loadFailed = $state(false);
    let view = $state<State>({ containerRunning: untrack(() => files.containerRunning), containers: [], containerLabels: {}, container: null, path: '', breadcrumbs: [], useHelper: false, shellUnavailable: false, helperError: null, entries: [] });
    let busy = $state<string | null>(null);
    let dragging = $state(false);
    let uploadInput = $state<HTMLInputElement>();
    let pendingDownloads = $state<string[]>([]);

    let newFileOpen = $state(false);
    let newFolderOpen = $state(false);
    let newName = $state('');
    let chmodEntry = $state<Entry | null>(null);
    let chmodMode = $state('');
    let renameEntry = $state<Entry | null>(null);
    let renameName = $state('');
    let deleteEntry = $state<Entry | null>(null);
    let editor = $state<{ name: string; path: string; content: string; language: string } | null>(null);
    let editorOpen = $state(false);
    let editorTooLarge = $state(false);

    let chmodOpen = $state(false);
    let renameOpen = $state(false);
    let deleteOpen = $state(false);

    const containerOptions = $derived(view.containers.map((name) => ({ value: name, label: view.containerLabels[name] ?? name })));

    function apply(answer: Answer | null): void {
        if (answer?.state) {
            view = answer.state;
        }
    }

    /** The state that the server needs for each action (Livewire keeps it in the component). */
    function context(): Record<string, unknown> {
        return { container: view.container, path: view.path, useHelper: view.useHelper };
    }

    async function call(url: string, data: Record<string, unknown> = {}): Promise<Answer | null> {
        const result = await sectionRequest<Answer>(url, { ...context(), ...data }, { reload: [] });
        if (!result.ok && Object.keys(result.errors).length) {
            toast('error', 'Error', Object.values(result.errors)[0]);
        }
        apply(result.body);
        return result.ok ? result.body : null;
    }

    /** Alpine run(): a label over the listing while an action runs. The short delay skips it for fast requests. */
    function run<T>(label: string, action: () => Promise<T>): Promise<T | void> {
        const timer = setTimeout(() => (busy = label), 150);
        return action().catch(() => {}).finally(() => {
            clearTimeout(timer);
            busy = null;
        });
    }

    async function loadFiles(): Promise<void> {
        loadFailed = false;
        const result = await sectionRequest<Answer>(urls.load, {}, { reload: [] });
        if (result.body?.loadFailed || !result.ok) {
            loadFailed = true;
            return;
        }
        apply(result.body);
        filesLoaded = true;
    }

    $effect(() => {
        if (untrack(() => !filesLoaded)) {
            void loadFiles();
        }
    });

    function goTo(path: string): void {
        void run('Loading files...', () => call(urls.list, { path }));
    }

    function open(entry: Entry): void {
        void run('Loading files...', () => call(urls.list, { name: entry.name }));
    }

    function selectContainer(value: unknown): void {
        if (typeof value !== 'string' || value === view.container) {
            return;
        }
        editorOpen = false;
        editor = null;
        void run('Loading files...', () => call(urls.list, { container: value, path: null, useHelper: false }));
    }

    function create(kind: 'file' | 'directory', event: SubmitEvent): void {
        event.preventDefault();
        const name = newName;
        newName = '';
        newFileOpen = false;
        newFolderOpen = false;
        void run(kind === 'file' ? 'Creating file...' : 'Creating folder...', () => call(urls.create, { kind, name }));
    }

    function submitChmod(event: SubmitEvent): void {
        event.preventDefault();
        const entry = chmodEntry;
        chmodOpen = false;
        if (entry) {
            void run('Updating permissions...', () => call(urls.chmod, { name: entry.name, mode: chmodMode }));
        }
    }

    function submitRename(event: SubmitEvent): void {
        event.preventDefault();
        const entry = renameEntry;
        renameOpen = false;
        if (entry) {
            void run('Renaming...', () => call(urls.rename, { name: entry.name, newName: renameName }));
        }
    }

    function submitDelete(): void {
        const entry = deleteEntry;
        deleteOpen = false;
        if (entry) {
            void run(entry.type === 'dir' ? 'Deleting folder...' : 'Deleting file...', () => call(urls.delete, { name: entry.name }));
        }
    }

    async function openEditor(entry: Entry): Promise<void> {
        const answer = await call(urls.read, { name: entry.name });
        if (answer?.editor) {
            editor = { name: entry.name, path: answer.editor.path, content: answer.editor.content, language: answer.editor.language };
            editorTooLarge = false;
            editorOpen = true;
        }
    }

    function saveEditor(event: SubmitEvent): void {
        event.preventDefault();
        const current = editor;
        // A cluster container takes at most this size per save: refuse it here, so the text stays in the editor.
        editorTooLarge = files.editorLimit !== null && current !== null && new Blob([current.content]).size > files.editorLimit.bytes;
        if (editorTooLarge) {
            return;
        }
        editorOpen = false;
        if (current) {
            void run('Saving file...', async () => {
                const answer = await call(urls.write, { name: current.name, content: current.content });
                if (answer) {
                    editor = null;
                }
            });
        }
    }

    /** The file of a cluster container, which comes back in the answer (ResourceFileBrowser::prepareDownload()), as base64. */
    function saveFile(file: { name: string; content: string }): void {
        const bytes = Uint8Array.from(atob(file.content), (character) => character.charCodeAt(0));
        const url = URL.createObjectURL(new Blob([bytes]));
        const link = document.createElement('a');
        link.href = url;
        link.download = file.name;
        link.click();
        URL.revokeObjectURL(url);
    }

    async function download(entry: Entry): Promise<void> {
        const answer = await call(urls.download, { name: entry.name });
        if (answer?.redirect) {
            window.location.href = keepSvelteUi(answer.redirect);
        } else if (answer?.file) {
            saveFile(answer.file);
        } else if (answer?.pending) {
            pendingDownloads = [...pendingDownloads, answer.pending];
        }
    }

    // wire:poll.3s="checkDownloads" while S3 downloads are prepared.
    $effect(() => {
        if (pendingDownloads.length === 0) {
            return;
        }
        const timer = setInterval(async () => {
            const result = await sectionRequest<Answer>(urls.downloads, { ids: pendingDownloads }, { reload: [] });
            for (const item of result.body?.finished ?? []) {
                pendingDownloads = pendingDownloads.filter((id) => id !== item.id);
                if (item.url) {
                    window.location.href = keepSvelteUi(item.url);
                } else if (item.message) {
                    toast('error', 'Error', item.message);
                }
            }
        }, 3000);
        return () => clearInterval(timer);
    });

    function uploadFile(file: File): void {
        void run('Uploading file...', async () => {
            const body = new FormData();
            body.append('upload', file);
            body.append('container', view.container ?? '');
            body.append('path', view.path);
            body.append('useHelper', view.useHelper ? '1' : '0');
            let response: Response;
            try {
                response = await fetch(urls.upload, {
                    method: 'POST',
                    credentials: 'same-origin',
                    headers: {
                        Accept: 'application/json',
                        'X-Requested-With': 'XMLHttpRequest',
                        'X-CSRF-TOKEN': document.querySelector<HTMLMetaElement>('meta[name="csrf-token"]')?.content ?? '',
                    },
                    body,
                });
            } catch {
                toast('error', 'Error', 'Something went wrong.');
                return;
            }
            const answer = (await response.json().catch(() => null)) as (Answer & { toasts?: { type: ToastType; title: string; description?: string }[]; errors?: Record<string, string[]>; message?: string }) | null;
            if (!response.ok) {
                toast('error', 'Error', Object.values(answer?.errors ?? {})[0]?.[0] ?? answer?.message ?? 'Something went wrong.');
                return;
            }
            for (const item of answer?.toasts ?? []) {
                toast(item.type, item.title, item.description ?? '');
            }
            apply(answer);
        });
    }

    function onUploadChange(event: Event): void {
        const input = event.currentTarget as HTMLInputElement;
        if (input.files?.length) {
            uploadFile(input.files[0]);
            input.value = '';
        }
    }

    function onDrop(event: DragEvent): void {
        event.preventDefault();
        dragging = false;
        if (event.dataTransfer?.files.length) {
            uploadFile(event.dataTransfer.files[0]);
        }
    }
</script>

<SettingsSection title="Files" helper="Browse and manage files inside the running container." flush>
    {#snippet badges()}
        {#if view.containerRunning && filesLoaded && view.containers.length > 1}
            <div class="-my-0.5 w-full sm:w-72">
                {#key view.container}
                    <Listbox id="file-browser-container" value={view.container} options={containerOptions} searchable portal
                        searchPlaceholder="Search containers" onchange={selectContainer} />
                {/key}
            </div>
        {/if}
    {/snippet}

    {#snippet actions()}
        <ExperimentalBadge />
        {#if view.containerRunning && filesLoaded && !view.shellUnavailable}
            <input type="file" class="hidden" bind:this={uploadInput} onchange={onUploadChange} />
            <Button title="Upload a file to this folder" onclick={() => uploadInput?.click()}>Upload</Button>

            <Dropdown panelClass="min-w-36! w-36!" role="menu">
                {#snippet trigger(isOpen)}
                    <Button aria-expanded={isOpen}>
                        New
                        <Reicon name="chevron-down" class="size-3.5" />
                    </Button>
                {/snippet}
                {#snippet children(close)}
                    <button type="button" class="listbox-option" role="menuitem" onclick={() => { close(); newName = ''; newFileOpen = true; }}>
                        <Reicon name="file" class="size-3.5 shrink-0" />
                        <span class="flex-1 text-left">New file</span>
                    </button>
                    <button type="button" class="listbox-option" role="menuitem" onclick={() => { close(); newName = ''; newFolderOpen = true; }}>
                        <Reicon name="folder" class="size-3.5 shrink-0" />
                        <span class="flex-1 text-left">New folder</span>
                    </button>
                {/snippet}
            </Dropdown>

            <Button title="Refresh this folder" onclick={() => goTo(view.path)}>Refresh</Button>
        {:else if !filesLoaded && !loadFailed}
            <!-- Disabled placeholders keep the header at its loaded height. -->
            <Button disabled>Upload</Button>
            <Button disabled>
                New
                <Reicon name="chevron-down" class="size-3.5" />
            </Button>
            <Button disabled>Refresh</Button>
        {/if}
    {/snippet}

    {#if loadFailed}
        <Empty title="Could not load files" description="Check the server connection and try again." />
        <div class="flex justify-center pb-4">
            <Button onclick={() => loadFiles()}>Retry</Button>
        </div>
    {:else if !filesLoaded}
        <div class="flex justify-center py-12">
            <Loading text="Loading files..." />
        </div>
    {:else if !view.containerRunning}
        <Empty title="Container is not running" description="Start the container to browse its files.">
            {#snippet icon()}<Reicon name="folder" class="size-8" />{/snippet}
        </Empty>
    {:else if view.shellUnavailable}
        <Empty title="File browser is not available" description={`Coolify cannot open the files of this container. ${view.helperError ?? ''}`}>
            {#snippet icon()}<Reicon name="folder" class="size-8" />{/snippet}
        </Empty>
    {:else}
        <div class="relative">
            {#if busy}
                <div class="absolute inset-0 z-10">
                    <div class="flex h-full items-start justify-center">
                        <div class="sticky top-[40vh] mt-12 inline-flex items-center gap-2 rounded-md bg-white px-3 py-1.5 text-[13px] text-neutral-500 shadow-sm ring-1 ring-black/5 dark:bg-coolgray-100 dark:text-fg-dim dark:ring-white/10">
                            <Loading />
                            <span>{busy}</span>
                        </div>
                    </div>
                </div>
            {/if}
            <div class={['transition-[filter,opacity] duration-150 motion-reduce:transition-none', busy && 'pointer-events-none select-none blur-[2px] opacity-60']}>
                <div class="flex flex-wrap items-center px-4 py-2.5 text-sm">
                    {#each view.breadcrumbs as crumb, index (crumb.path)}
                        {#if index > 1}
                            <span class="text-coollabs-subtle">/</span>
                        {/if}
                        <button type="button" onclick={() => goTo(crumb.path)}
                            class={index === view.breadcrumbs.length - 1
                                ? 'text-current font-medium cursor-default'
                                : 'cursor-pointer text-coollabs-subtle underline-offset-4 hover:text-current hover:underline'}>
                            {crumb.label}
                        </button>
                    {/each}
                </div>

                <!-- svelte-ignore a11y_no_static_element_interactions -->
                <div class={['transition-[box-shadow] duration-150 ease-out motion-reduce:transition-none', dragging && 'ring-2 ring-coollabs/40 dark:ring-white/30']}
                    ondragover={(event) => { event.preventDefault(); dragging = true; }}
                    ondragleave={(event) => { event.preventDefault(); dragging = false; }}
                    ondrop={onDrop}>
                    {#if view.entries.length === 0}
                        <Empty size="sm" title="This folder is empty" description="Upload a file to get started.">
                            {#snippet icon()}<Reicon name="folder" class="size-8" />{/snippet}
                        </Empty>
                    {:else}
                        <div class="data-table w-full">
                            <div class="data-table-header file-table-grid">
                                <span></span>
                                <span>Name</span>
                                <span>Perms</span>
                                <span>Owner</span>
                                <span>Group</span>
                                <span class="text-right">Size</span>
                                <span>Modified</span>
                                <span class="text-right">Actions</span>
                            </div>
                            {#each view.entries as entry (entry.name)}
                                <div class="data-table-row file-table-grid">
                                    <div class="flex items-center">
                                        <Reicon name={entry.type === 'dir' ? 'folder-filled' : 'file'}
                                            class={entry.type === 'dir' ? 'text-coollabs dark:text-neutral-200' : 'text-coollabs-subtle opacity-70'} />
                                    </div>
                                    <div class="min-w-0">
                                        {#if entry.type === 'dir'}
                                            <button type="button" onclick={() => open(entry)}
                                                class="block w-full cursor-pointer truncate text-left font-medium hover:text-coollabs hover:underline dark:hover:text-white">{entry.name}</button>
                                        {:else}
                                            <span class="block truncate">{entry.name}</span>
                                        {/if}
                                    </div>
                                    <div class="min-w-0">
                                        <button type="button" title="Edit permissions" onclick={() => { chmodEntry = entry; chmodMode = entry.perms; chmodOpen = true; }}
                                            class="cursor-pointer rounded-md px-1.5 py-0.5 font-mono text-xs text-coollabs-subtle hover:bg-black/5 hover:text-current dark:hover:bg-white/[0.06]">
                                            {entry.perms || '-'}
                                        </button>
                                    </div>
                                    <div class="min-w-0 truncate text-coollabs-subtle">{entry.owner || '-'}</div>
                                    <div class="min-w-0 truncate text-coollabs-subtle">{entry.group || '-'}</div>
                                    <div class="text-right text-coollabs-subtle tabular-nums">{entry.sizeLabel}</div>
                                    <div class="text-coollabs-subtle tabular-nums">{entry.mtimeLabel}</div>
                                    <div class="flex items-center justify-end">
                                        <RowActions label="File actions">
                                            {#if entry.type !== 'dir'}
                                                <RowAction onclick={() => run('Opening file...', () => openEditor(entry))}>Edit</RowAction>
                                            {/if}
                                            <RowAction onclick={() => run(entry.type === 'dir' ? 'Preparing folder download...' : 'Preparing file download...', () => download(entry))}>Download</RowAction>
                                            <RowAction onclick={() => { renameEntry = entry; renameName = entry.name; renameOpen = true; }}>Rename</RowAction>
                                            {#snippet danger()}
                                                <RowAction onclick={() => { deleteEntry = entry; deleteOpen = true; }}>Delete</RowAction>
                                            {/snippet}
                                        </RowActions>
                                    </div>
                                </div>
                            {/each}
                        </div>
                    {/if}
                </div>
            </div>
        </div>
    {/if}
</SettingsSection>

<Modal title="New file" bind:open={newFileOpen}>
    <form onsubmit={(event) => create('file', event)} class="flex flex-col gap-4">
        <Input id="newFileName" label="File name" bind:value={newName} placeholder="config.yml" required />
        <div class="flex justify-end">
            <Button type="submit" isHighlighted>Create file</Button>
        </div>
    </form>
</Modal>

<Modal title="New folder" bind:open={newFolderOpen}>
    <form onsubmit={(event) => create('directory', event)} class="flex flex-col gap-4">
        <Input id="newFolderName" label="Folder name" bind:value={newName} placeholder="plugins" required />
        <div class="flex justify-end">
            <Button type="submit" isHighlighted>Create folder</Button>
        </div>
    </form>
</Modal>

<Modal title="Change permissions" bind:open={chmodOpen}>
    <form onsubmit={submitChmod} class="flex flex-col gap-4">
        <p class="text-sm text-coollabs-subtle">
            Set the octal permission mode for
            <span class="font-medium">{chmodEntry?.name}</span>.
        </p>
        <Input id="chmodMode" label="Octal mode" bind:value={chmodMode} placeholder="644" required />
        <div class="flex justify-end">
            <Button type="submit" isHighlighted>Apply</Button>
        </div>
    </form>
</Modal>

<Modal title="Rename" bind:open={renameOpen}>
    <form onsubmit={submitRename} class="flex flex-col gap-4">
        <Input id="renameName" label="New name" bind:value={renameName} required />
        <div class="flex justify-end">
            <Button type="submit" isHighlighted>Rename</Button>
        </div>
    </form>
</Modal>

<Modal title="Delete this item?" bind:open={deleteOpen}>
    <div class="flex flex-col gap-4">
        <p class="text-sm text-coollabs-subtle">
            This permanently deletes
            <span class="font-medium">{deleteEntry?.name}</span>
            inside the container. This cannot be undone.
        </p>
        <div class="flex justify-end">
            <Button isError onclick={submitDelete}>Delete</Button>
        </div>
    </div>
</Modal>

<Modal title="Edit file" bind:open={editorOpen} isLarge>
    {#if editor}
        <form onsubmit={saveEditor} class="flex flex-col gap-4">
            {#if editorTooLarge}
                <p class="text-sm text-error">
                    Files larger than {files.editorLimit?.label} cannot be saved in a cluster container. Copy your changes before you close the editor.
                </p>
            {/if}
            <div class="flex items-center justify-between gap-2">
                <p class="truncate font-mono text-xs text-coollabs-subtle">{editor.path}</p>
                {#if editor.language}
                    <span class="shrink-0 rounded-md bg-coollabs/10 px-1.5 py-0.5 font-mono text-[11px] text-coollabs dark:bg-white/[0.08] dark:text-neutral-200">{editor.language}</span>
                {/if}
            </div>
            <div class="min-w-0">
                <MonacoEditor id="editorContent" bind:value={editor.content} language={editor.language || 'plaintext'} autofocus />
            </div>
            <div class="flex justify-end gap-2">
                <Button onclick={() => { editorOpen = false; editor = null; }}>Cancel</Button>
                <Button type="submit" isHighlighted>Save changes</Button>
            </div>
        </form>
    {/if}
</Modal>
