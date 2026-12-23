<script lang="ts">
    // The select-postgresql-type and select-redis-type steps of livewire/project/new/select.blade.php
    // (x-data="{ selecting: false }", $wire.setDatabaseImage()).
    let { kind, onselect }: { kind: 'postgresql' | 'redis'; onselect: (image: string) => Promise<boolean> } = $props();

    type ImageOption = { image: string; title: string; badge?: 'default' | 'amd'; description: string; docs: string };

    const postgresql: ImageOption[] = [
        { image: 'postgres:19-alpine', title: 'PostgreSQL 19', badge: 'default', description: 'PostgreSQL is a powerful, open-source object-relational database system (no extensions).', docs: 'https://hub.docker.com/_/postgres/' },
        { image: 'postgres:18-alpine', title: 'PostgreSQL 18', description: 'PostgreSQL is a powerful, open-source object-relational database system (no extensions).', docs: 'https://hub.docker.com/_/postgres/' },
        { image: 'postgres:17-alpine', title: 'PostgreSQL 17', description: 'PostgreSQL is a powerful, open-source object-relational database system (no extensions).', docs: 'https://hub.docker.com/_/postgres/' },
        { image: 'postgres:16-alpine', title: 'PostgreSQL 16', description: 'PostgreSQL is a powerful, open-source object-relational database system (no extensions).', docs: 'https://hub.docker.com/_/postgres/' },
        { image: 'supabase/postgres:17.11.0.018', title: 'Supabase PostgreSQL', description: 'Supabase is a modern, open-source alternative to PostgreSQL with lots of extensions.', docs: 'https://github.com/supabase/postgres' },
        { image: 'postgis/postgis:18-3.7-alpine', title: 'PostGIS', badge: 'amd', description: 'PostGIS is a PostgreSQL extension for geographic objects.', docs: 'https://github.com/postgis/docker-postgis' },
        { image: 'pgvector/pgvector:pg18', title: 'PGVector 18', description: 'PGVector is a PostgreSQL extension for vector data types.', docs: 'https://github.com/pgvector/pgvector' },
        { image: 'pgvector/pgvector:pg17', title: 'PGVector 17', description: 'PGVector is a PostgreSQL extension for vector data types.', docs: 'https://github.com/pgvector/pgvector' },
    ];
    const redis: ImageOption[] = [
        { image: 'valkey/valkey:9-alpine', title: 'Valkey 9', badge: 'default', description: 'An open-source (BSD) fork of Redis from the Linux Foundation. It works with all Redis clients.', docs: 'https://hub.docker.com/r/valkey/valkey/' },
        { image: 'redis:8', title: 'Redis 8', description: 'The original in-memory key-value store.', docs: 'https://hub.docker.com/_/redis/' },
    ];
    const options = $derived(kind === 'postgresql' ? postgresql : redis);

    let selecting = $state(false);
    async function choose(image: string): Promise<void> {
        if (selecting) return;
        selecting = true;
        // A refused choice leaves the step disabled, as the Alpine `selecting` flag does.
        await onselect(image);
    }
</script>

<div>
    <div class="mb-4">
        {#if kind === 'postgresql'}
            <h2 class="text-[15px]! font-semibold!">Select a PostgreSQL image</h2>
            <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">Use PostgreSQL 19 unless the workload
                needs bundled extensions.</p>
        {:else}
            <h2 class="text-[15px]! font-semibold!">Select a Redis or Valkey image</h2>
            <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">Both work with the same clients, commands,
                and configuration.</p>
        {/if}
    </div>
    <div class="grid grid-cols-1 gap-3 lg:grid-cols-2">
        {#each options as option (option.image)}
            <div class="relative">
                <button type="button" class={['group flex min-h-24 w-full text-left items-center gap-3 rounded-xl border border-neutral-200 bg-white p-4 transition-colors hover:border-neutral-300 dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]', selecting ? 'cursor-not-allowed opacity-50' : 'cursor-pointer']}
                    disabled={selecting} onclick={() => choose(option.image)}>
                    <div class="flex flex-col">
                        <div class="text-[13px] font-semibold text-black dark:text-fg">{option.title}{#if option.badge === 'default'}{' '}<span
                                class="ml-1 rounded-full bg-coollabs/10 px-2 py-0.5 text-[10px] font-medium text-coollabs dark:bg-brand/15 dark:text-brand-light">Default</span>{:else if option.badge === 'amd'}{' '}<span
                                class="ml-1 text-[10px] font-medium text-amber-600 dark:text-amber-300">AMD only</span>{/if}
                        </div>
                        <div class="mt-1 pr-8 text-[11px] leading-4 text-neutral-500 dark:text-fg-faint">
                            {option.description}
                        </div>
                    </div>
                </button>
                <a href={option.docs} target="_blank"
                    onclick={(event) => event.stopPropagation()}
                    class="absolute top-2 right-2 flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                    title="View documentation">
                    <svg class="w-4 h-4 text-neutral-600 dark:text-neutral-400" fill="none"
                        stroke="currentColor" viewBox="0 0 24 24">
                        <path stroke-linecap="round" stroke-linejoin="round" stroke-width="2"
                            d="M9 12h6m-6 4h6m2 5H7a2 2 0 01-2-2V5a2 2 0 012-2h5.586a1 1 0 01.707.293l5.414 5.414a1 1 0 01.293.707V19a2 2 0 01-2 2z" />
                    </svg>
                </a>
            </div>
        {/each}
    </div>
</div>
