<script lang="ts">
    // components/forms/repository-paths.blade.php (compose variant): the base directory and the Compose file location,
    // with the resolved file and the hints about a repeated base directory and a Compose file in a subdirectory.
    import Callout from '@/components/ui/Callout.svelte';
    import Input from '@/components/ui/Input.svelte';

    let { base = $bindable('/'), file = $bindable(''), fileLabel, defaultFile, class: className = '' }: {
        base: string;
        file: string;
        fileLabel: string;
        defaultFile: string;
        class?: string;
    } = $props();

    function normalize(path: string | null | undefined): string {
        const trimmed = (path ?? '').trim().replace(/\/+$/, '');
        return trimmed === '' || trimmed.startsWith('/') ? trimmed : '/' + trimmed;
    }
    const directory = $derived(normalize(base));
    const location = $derived(normalize(file) || defaultFile);
    const repeatsBase = $derived(directory !== '' && location.startsWith(directory + '/'));
    const suggestion = $derived(location.slice(directory.length));
    const fileDirectory = $derived(location.slice(0, location.lastIndexOf('/')));
    const composeInSubdirectory = $derived(fileDirectory !== '' && !repeatsBase);

    function useFileDirectoryAsBase(): void {
        const directoryOfFile = fileDirectory;
        file = location.slice(directoryOfFile.length);
        base = directory + directoryOfFile;
    }
</script>

<div class={['grid gap-4', className]}>
    <Input label="Base directory" placeholder="/"
        helper="Repository directory used as the build root. Useful for monorepos." bind:value={base}
        onblur={() => (base = directory || '/')} />
    <Input label={fileLabel} placeholder={defaultFile} helper="Path relative to the base directory."
        bind:value={file} onblur={() => (file = location)} />
    <p class="col-span-full text-xs text-neutral-500 dark:text-fg-dim">
        Resolved file:
        <code class="font-mono text-coollabs dark:text-brand-light">{directory + location}</code>
    </p>
    {#if repeatsBase}
        <Callout class="col-span-full" title="Base directory is repeated">
            {fileLabel} is relative to the base directory, so it should not start with
            <code class="rounded bg-black/10 px-1 dark:bg-white/10">{directory}</code> again.
            <button type="button" class="font-medium underline" onclick={() => (file = suggestion)}>Use <span>{suggestion}</span></button>
        </Callout>
    {/if}
    {#if composeInSubdirectory}
        <Callout class="col-span-full" title="Relative paths resolve from the base directory">
            Docker Compose runs in the base directory
            <code class="rounded bg-black/10 px-1 dark:bg-white/10">{directory || '/'}</code>,
            not in the directory of the Compose file. Relative paths in the file, such as a build context of
            <code class="rounded bg-black/10 px-1 dark:bg-white/10">..</code>, resolve from the base directory.
            If these paths are relative to the Compose file, set the base directory to
            <code class="rounded bg-black/10 px-1 dark:bg-white/10">{directory + fileDirectory}</code>.
            <button type="button" class="font-medium underline" onclick={useFileDirectoryAsBase}>Use <span>{directory + fileDirectory}</span> as base directory</button>
        </Callout>
    {/if}
</div>
