<script lang="ts">
    // components/backup-sidebar.blade.php (context application): the menu of one backup schedule, in the page (CSS
    // hides it; it keeps the command palette items) and teleported into the main sidebar one level below the
    // application menu (x-main-nav-menu depth 1).
    import { teleport } from '@/components/server/api';
    import Reicon from '@/components/ui/Reicon.svelte';
    import { visit } from '@/lib/shell.svelte';

    export type BackupNavLinks = { back: string; general: string; executions: string; danger: string; searchItems: unknown[] };

    let { nav, section }: { nav: BackupNavLinks; section: string } = $props();

    const items = [
        { key: 'general', label: 'General', icon: 'settings' },
        { key: 'executions', label: 'Executions', icon: 'browser-terminal' },
        { key: 'danger', label: 'Danger Zone', icon: 'danger' },
    ] as const;
</script>

{#snippet menu()}
    <nav aria-label="Backup settings" class="grid grid-cols-1 gap-0.5">
        <a class="menu-item" data-page-only href={nav.back} use:visit>
            <Reicon name="logout" class="menu-item-icon rotate-180" />
            <span class="menu-item-label">Back to backups</span>
        </a>

        {#each items as item (item.key)}
            {#if item.key === 'danger'}
                <div class="col-span-full my-2 border-t border-neutral-200 dark:border-white/[0.06]" aria-hidden="true"></div>
            {/if}
            <a class={['menu-item', section === item.key && 'menu-item-active']} href={nav[item.key]} use:visit>
                <Reicon name={item.icon} class="menu-item-icon" />
                <span class="menu-item-label">{item.label}</span>
            </a>
        {/each}
    </nav>
{/snippet}

<aside class="application-settings-navigation in-main-nav min-w-0" data-settings-search-items={JSON.stringify(nav.searchItems)}>
    {@render menu()}
</aside>
<div use:teleport={'main-nav-context-1'} class="nav-context-menu">
    {@render menu()}
</div>
