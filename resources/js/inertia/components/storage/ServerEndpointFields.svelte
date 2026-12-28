<script lang="ts">
    // livewire/storage/server-endpoint-fields.blade.php: the host, port, and directory of an SFTP or FTP storage.
    let { parts = $bindable(), portPlaceholder, disabled = false }: {
        parts: { host: string; port: number | string | null; path: string };
        portPlaceholder: string;
        disabled?: boolean;
    } = $props();
</script>

<div class="grid gap-4 sm:grid-cols-[minmax(0,1fr)_8rem]">
    <div class="min-w-0">
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for="serverParts-host" class="mb-0! flex items-center gap-1.5 leading-4">
                Host <span class="text-helper">*</span>
            </label>
        </div>
        <input id="serverParts-host" type="text" class="input" bind:value={parts.host}
            placeholder="backup.example.com or 192.168.1.50" autocomplete="off" required {disabled} />
    </div>
    <div class="min-w-0">
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for="serverParts-port" class="mb-0! flex items-center gap-1.5 leading-4">Port</label>
        </div>
        <input id="serverParts-port" type="number" class="input" bind:value={parts.port}
            placeholder={portPlaceholder} min="1" max="65535" inputmode="numeric" {disabled} />
    </div>
    <div class="min-w-0 sm:col-span-2">
        <div class="mb-1.5 flex h-4 w-full items-center gap-1.5">
            <label for="serverParts-path" class="mb-0! flex items-center gap-1.5 leading-4">Directory</label>
        </div>
        <input id="serverParts-path" type="text" class="input" bind:value={parts.path}
            placeholder="backups/coolify" autocomplete="off" {disabled} />
        <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
            Absolute path from the root of the server, also without a leading slash. For example, home/backups on a
            Hetzner Storage Box, where only home is writable. Leave it empty to use the login directory.
        </p>
    </div>
</div>
