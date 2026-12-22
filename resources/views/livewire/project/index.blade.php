<div class="application-settings-form w-full">
    <x-slot:title>
        Projects | Coolify
    </x-slot>

    <div x-data="projectsIndex()" class="w-full">
        <header class="mb-5 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
            <h1 class="min-w-0 truncate text-[24px]! leading-7! font-semibold! tracking-tight!">Projects</h1>
            @can('createAnyResource')
                <div class="w-fit shrink-0">
                    <x-modal-input title="New Project">
                        <x-slot:content>
                            <button type="button"
                                class="button button-highlighted">
                                <x-reicon name="plus" class="size-3.5" />
                                New project
                            </button>
                        </x-slot:content>
                        <livewire:project.add-empty />
                    </x-modal-input>
                </div>
            @endcan
        </header>

        @if ($projects->isEmpty())
            <x-empty title="No projects yet"
                description="Create a project to organize your environments and resources."
                icon-name="projects">
                <x-slot:contents>
                    <a class="text-[12px] font-medium text-coollabs hover:underline dark:text-brand-light"
                        href="{{ route('onboarding') }}" {{ wireNavigate() }}>
                        Open onboarding
                    </a>
                </x-slot:contents>
            </x-empty>
        @else
            <div class="mb-3 flex flex-col gap-3 sm:flex-row sm:items-center sm:justify-between">
                <div class="relative w-full sm:max-w-sm">
                    <x-reicon name="search"
                        class="pointer-events-none absolute top-1/2 left-2.5 z-10 size-3.5 -translate-y-1/2 text-neutral-400 dark:text-fg-faint" />
                    <input x-model.debounce.150ms="search" x-on:input="page = 1" type="search"
                        placeholder="Search projects"
                        class="h-8! w-full rounded-lg! border-neutral-200! bg-white! py-0! pr-8! pl-8! text-[12px]! shadow-none! placeholder:text-neutral-400 focus:border-accent! focus:ring-0! dark:border-white/[0.08]! dark:bg-white/[0.035]! dark:text-fg! dark:placeholder:text-fg-faint">
                    <button x-cloak x-show="search" x-on:click="search = ''; page = 1" type="button"
                        class="absolute top-1/2 right-2 flex size-5 -translate-y-1/2 items-center justify-center rounded text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.07] dark:hover:text-fg"
                        aria-label="Clear search">
                        <span class="text-sm leading-none">×</span>
                    </button>
                </div>

                <div class="flex flex-wrap items-center gap-2">
                    <div x-show="serverOptions.length > 0">
                        <x-table.dropdown panel-class="w-64! overflow-hidden! p-0!" :multiselectable="true">
                            <x-slot:trigger>
                                <button type="button" class="button max-w-64"
                                    :class="serverFilters.length > 0 && 'button-highlighted'"
                                    :title="filterButtonText" aria-haspopup="listbox" :aria-expanded="open">
                                    <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none" aria-hidden="true">
                                        <path d="M4 6h16M7 12h10M10 18h4" stroke="currentColor" stroke-width="1.7"
                                            stroke-linecap="round" />
                                    </svg>
                                    <span class="truncate" x-text="filterButtonText">Filter</span>
                                </button>
                            </x-slot:trigger>
                            <div class="max-h-80 overflow-y-auto p-1">
                                <div class="px-2 pt-2 pb-1 text-[10px] font-semibold uppercase tracking-wide text-neutral-400 dark:text-fg-faint">
                                    Servers
                                </div>
                                <template x-for="server in serverOptions" :key="server">
                                    <button type="button" class="listbox-option" x-on:click="toggleServerFilter(server)">
                                        <span class="min-w-0 flex-1 truncate" x-text="server"></span>
                                        <span class="flex size-4 shrink-0 items-center justify-center rounded-[5px] border"
                                            :class="serverFilters.includes(server)
                                                ? 'border-coollabs bg-coollabs text-white dark:border-brand dark:bg-brand dark:text-white'
                                                : 'border-neutral-300 bg-white dark:border-white/[0.14] dark:bg-white/[0.045]'">
                                            <svg x-show="serverFilters.includes(server)" class="size-3" viewBox="0 0 12 12"
                                                fill="none" aria-hidden="true">
                                                <path d="m2.25 6.15 2.35 2.3 5.15-5" stroke="currentColor"
                                                    stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" />
                                            </svg>
                                        </span>
                                    </button>
                                </template>
                            </div>
                            <div class="border-t border-neutral-200 bg-white p-1 dark:border-white/10 dark:bg-raised">
                                <button type="button" class="listbox-option justify-center! text-center!"
                                    x-on:click="serverFilters = []; page = 1">
                                    Clear filters
                                </button>
                            </div>
                        </x-table.dropdown>
                    </div>

                    <div :class="viewMode === 'grid' ? '' : 'min-[641px]:hidden'">
                        <x-table.dropdown panel-class="w-52!">
                            <x-slot:trigger>
                                <button type="button" class="button" aria-haspopup="listbox" :aria-expanded="open">
                                    <svg class="size-3.5 opacity-65" viewBox="0 0 24 24" fill="none"
                                        aria-hidden="true">
                                        <path d="M8 5v14m0 0-3-3m3 3 3-3M16 19V5m0 0-3 3m3-3 3 3"
                                            stroke="currentColor" stroke-width="1.7" stroke-linecap="round"
                                            stroke-linejoin="round" />
                                    </svg>
                                    Sort
                                </button>
                            </x-slot:trigger>
                                <template x-for="option in sortOptions" :key="option.value">
                                    <button type="button"
                                        class="listbox-option"
                                        x-on:click="sortBy = option.value; close(); page = 1">
                                        <span class="flex-1" x-text="option.label"></span>
                                        <svg x-show="sortBy === option.value" class="size-3.5 text-black dark:text-fg"
                                            viewBox="0 0 12 12" fill="none" aria-hidden="true">
                                            <path d="m2.5 6.25 2.1 2.1 4.9-5" stroke="currentColor"
                                                stroke-width="1.4" stroke-linecap="round" stroke-linejoin="round" />
                                        </svg>
                                    </button>
                                </template>
                        </x-table.dropdown>
                    </div>

                    <x-canvas-view-toggle :list-url="route('project.index')"
                        :canvas-url="route('project.canvas.index')" />
                </div>
            </div>

            <div x-cloak x-show="viewMode === 'grid'">
                <div class="grid grid-cols-1 gap-3 sm:grid-cols-2 lg:grid-cols-4">
                    <template x-for="project in paginatedProjects" :key="project.uuid">
                        <article
                            class="group relative flex min-h-28 flex-col rounded-xl border border-neutral-200 bg-white p-3 shadow-sm transition-all hover:-translate-y-px hover:border-neutral-300 hover:shadow-md dark:border-white/[0.08] dark:bg-white/[0.05] dark:hover:border-white/[0.14]">
                            <a :href="project.href" {{ wireNavigate() }} class="absolute inset-0 rounded-xl"
                                :aria-label="`Open ${project.name}`"></a>
                            <div class="flex items-start gap-3">
                                <div
                                    class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                    <template x-if="project.iconUrl">
                                        <img :src="project.iconUrl" :alt="`${project.name} icon`" class="h-full w-full rounded-lg object-cover">
                                    </template>
                                    <template x-if="!project.iconUrl">
                                        <x-reicon name="projects" class="size-4" />
                                    </template>
                                </div>
                                <div class="min-w-0 flex-1 self-center">
                                    <h2
                                        class="truncate text-[13px]! leading-4! font-semibold! text-black dark:text-fg"
                                        x-text="project.name"></h2>
                                    <p class="mt-0.5 truncate text-[11px] text-neutral-500 dark:text-fg-faint"
                                        x-show="project.description?.trim()"
                                        x-text="project.description"></p>
                                </div>
                            </div>

                            <p x-show="project.serverNames.length > 0"
                                class="relative z-10 mt-2 mb-2.5 flex w-fit max-w-full min-w-0 items-center text-[11px] text-neutral-500 dark:text-fg-dim"
                                :data-tooltip="project.serverNames.join(', ')">
                                <span class="truncate" x-text="serverSummary(project)"></span>
                            </p>

                            <div class="mt-auto flex items-center justify-between gap-3 border-t border-neutral-100 pt-2.5 dark:border-white/[0.06]">
                                <p class="project-card-stats relative z-10 min-w-0">
                                    <b x-text="project.environmentCount"></b>
                                    <span x-text="Number(project.environmentCount) === 1 ? 'environment' : 'environments'"></span>
                                    <span class="project-card-stats-dot" aria-hidden="true">&middot;</span>
                                    <b x-text="project.resourceCount"></b>
                                    <span x-text="Number(project.resourceCount) === 1 ? 'resource' : 'resources'"></span>
                                </p>

                                <div class="relative z-10 flex shrink-0 items-center gap-0.5">
                                    <a x-show="project.addResourceHref" :href="project.addResourceHref"
                                        {{ wireNavigate() }}
                                        class="card-icon-button flex size-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black"
                                        title="Add resource" :aria-label="`Add resource to ${project.name}`">
                                        <x-reicon name="plus" class="size-3" />
                                    </a>
                                    <a x-show="project.settingsHref" :href="project.settingsHref" {{ wireNavigate() }}
                                        class="card-icon-button flex size-7.5 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black"
                                        title="Project settings" :aria-label="`Open settings for ${project.name}`">
                                        <x-reicon name="settings" class="size-3" />
                                    </a>
                                </div>
                            </div>
                        </article>
                    </template>
                </div>
                <x-client-pagination total="filteredProjects.length" x-show="filteredProjects.length > 0" class="mt-3 rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]"
                    summary="`${rangeStart}-${rangeEnd} of ${filteredProjects.length}`" page-size-model="pageSize"
                    storage-key="coolify.page-size.projects" :options="[12, 24, 48, 96]" />
            </div>

            <div x-show="viewMode === 'table'"
                class="overflow-hidden rounded-xl border border-neutral-200 bg-white shadow-sm dark:border-white/[0.08] dark:bg-white/[0.05]">
                <div
                    class="projects-table-grid border-b border-neutral-200 bg-neutral-50 px-4 py-2.5 text-[11px] font-medium text-neutral-500 dark:border-white/[0.08] dark:bg-white/[0.05] dark:text-fg-faint">
                    <x-table.sort-header label="Project" asc="name-asc" desc="name-desc" then="page = 1" />
                    <x-table.sort-header label="Contents" asc="resources-asc" desc="resources-desc" first="desc" then="page = 1" />
                    <x-table.sort-header label="Server" asc="server-asc" desc="server-desc" then="page = 1" />
                    <x-table.sort-header label="Created" asc="created-asc" desc="created-desc" first="desc" then="page = 1" />
                    <x-table.sort-header label="Description" asc="description-asc" desc="description-desc" then="page = 1"
                        class="project-description" />
                    <span class="text-right">Actions</span>
                </div>

                <template x-for="project in paginatedProjects" :key="project.uuid">
                    <div
                        class="projects-table-grid group min-h-14 items-center border-b border-neutral-200 px-4 py-2.5 transition-colors last:border-b-0 hover:bg-neutral-50 dark:border-white/[0.07] dark:hover:bg-white/[0.025]">
                        <div class="flex min-w-0 items-center gap-3">
                            <div
                                class="resource-glyph flex size-8 shrink-0 items-center justify-center rounded-lg border border-neutral-200 bg-neutral-50 text-neutral-500">
                                <template x-if="project.iconUrl">
                                    <img :src="project.iconUrl" :alt="`${project.name} icon`" class="h-full w-full rounded-lg object-cover">
                                </template>
                                <template x-if="!project.iconUrl">
                                    <x-reicon name="projects" class="size-4" />
                                </template>
                            </div>
                            <a :href="project.href" {{ wireNavigate() }}
                                class="truncate text-[13px] font-semibold text-black hover:underline dark:text-fg"
                                x-text="project.name"></a>
                        </div>

                        <div class="flex items-center gap-3 text-[12px] font-medium text-neutral-600 dark:text-fg-dim">
                            <span class="inline-flex items-center gap-1" data-tooltip="Environments"
                                aria-label="Environments">
                                <x-reicon name="layers" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                                <span x-text="project.environmentCount"></span>
                            </span>
                            <span class="inline-flex items-center gap-1" data-tooltip="Resources" aria-label="Resources">
                                <x-reicon name="grid" class="size-3.5 text-neutral-400 dark:text-fg-faint" />
                                <span x-text="project.resourceCount"></span>
                            </span>
                        </div>
                        <div class="flex min-w-0 items-center gap-1 text-[12px] text-neutral-600 dark:text-fg-dim">
                            <template x-if="project.serverNames.length > 0">
                                <button type="button" class="table-filter-value truncate"
                                    x-on:click="toggleServerFilter(project.serverNames[0])"
                                    x-bind:title="`Filter by ${project.serverNames[0]}`"
                                    x-text="project.serverNames[0]"></button>
                            </template>
                            <span x-show="project.serverNames.length > 1" class="shrink-0 text-neutral-400 dark:text-fg-faint"
                                :data-tooltip="project.serverNames.join(', ')" x-text="`+${project.serverNames.length - 1}`"></span>
                            <span x-show="project.serverNames.length === 0" class="text-neutral-400 dark:text-fg-faint">-</span>
                        </div>
                        <div class="truncate text-[12px] text-neutral-500 dark:text-fg-dim"
                            x-text="project.createdAt"></div>
                        <p class="project-description truncate text-[12px] text-neutral-500 dark:text-fg-dim"
                            x-text="project.description || '-'"></p>

                        <div class="flex items-center justify-end gap-0.5">
                            <a x-show="project.addResourceHref" :href="project.addResourceHref" {{ wireNavigate() }}
                                class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                title="Add resource" :aria-label="`Add resource to ${project.name}`">
                                <x-reicon name="plus" class="size-3.5" />
                            </a>
                            <a x-show="project.settingsHref" :href="project.settingsHref" {{ wireNavigate() }}
                                class="flex size-7 items-center justify-center rounded-md text-neutral-400 transition-colors hover:bg-neutral-100 hover:text-black dark:text-fg-faint dark:hover:bg-white/[0.06] dark:hover:text-fg"
                                title="Project settings" :aria-label="`Open settings for ${project.name}`">
                                <x-reicon name="settings" class="size-3.5" />
                            </a>
                        </div>
                    </div>
                </template>
                <x-client-pagination total="filteredProjects.length" x-show="filteredProjects.length > 0"
                    summary="`${rangeStart}-${rangeEnd} of ${filteredProjects.length}`" page-size-model="pageSize"
                    storage-key="coolify.page-size.projects" :options="[12, 24, 48, 96]" />
            </div>

            <div x-show="filteredProjects.length === 0"
                class="flex min-h-52 flex-col items-center justify-center rounded-xl border border-neutral-200 bg-white px-6 text-center dark:border-white/[0.08] dark:bg-white/[0.05]">
                <x-reicon name="search" class="mb-3 size-6 text-neutral-300 dark:text-fg-faint" />
                <p class="text-[13px] font-medium">No matching projects</p>
                <p class="mt-1 text-[12px] text-neutral-500 dark:text-fg-dim">
                    Try a different search.
                </p>
            </div>
        @endif
    </div>
</div>

<script>
    function projectsIndex() {
        return {
            search: '',
            serverFilters: [],
            sortBy: 'name-asc',
            sortOpen: false,
            viewMode: @js($this->listView('projects', 'grid')),
            page: 1,
            pageSize: 12,
            projects: @js($projectsJs),
            sortOptions: [{
                    value: 'name-asc',
                    label: 'Name A–Z'
                },
                {
                    value: 'name-desc',
                    label: 'Name Z–A'
                },
                {
                    value: 'resources-desc',
                    label: 'Most resources'
                },
                {
                    value: 'environments-desc',
                    label: 'Most environments'
                },
            ],
            get serverOptions() {
                return [...new Set(this.projects.flatMap((project) => project.serverNames))]
                    .sort((first, second) => first.localeCompare(second));
            },
            get filterButtonText() {
                if (this.serverFilters.length === 0) return 'Filter';
                if (this.serverFilters.length === 1) return this.serverFilters[0];
                return `${this.serverFilters[0]} +${this.serverFilters.length - 1}`;
            },
            serverSummary(project) {
                const [first, ...others] = project.serverNames;
                return others.length > 0 ? `${first} +${others.length}` : first;
            },
            toggleServerFilter(server) {
                this.serverFilters = this.serverFilters.includes(server)
                    ? this.serverFilters.filter((selected) => selected !== server)
                    : [...this.serverFilters, server];
                this.page = 1;
            },
            get filteredProjects() {
                const query = this.search.trim().toLowerCase();
                const projects = this.projects.filter((project) => {
                    const matchesServer = this.serverFilters.length === 0 ||
                        project.serverNames.some((server) => this.serverFilters.includes(server));
                    const searchable = [project.name, project.description, ...project.serverNames]
                        .filter(Boolean)
                        .join(' ')
                        .toLowerCase();

                    return matchesServer && (!query || searchable.includes(query));
                });

                const [column, direction] = this.sortBy.split('-');
                const sortValues = {
                    name: (project) => project.name,
                    resources: (project) => Number(project.resourceCount),
                    environments: (project) => Number(project.environmentCount),
                    created: (project) => Date.parse(project.createdAt) || 0,
                    description: (project) => project.description || '',
                    server: (project) => project.serverNames[0] || '',
                };
                const sortValue = sortValues[column] || sortValues.name;
                const order = direction === 'desc' ? -1 : 1;
                const compare = (first, second) => typeof first === 'number' ?
                    first - second :
                    first.localeCompare(second);

                return projects.sort((first, second) =>
                    order * compare(sortValue(first), sortValue(second)) ||
                    first.name.localeCompare(second.name));
            },
            get totalPages() {
                return Math.max(1, Math.ceil(this.filteredProjects.length / this.pageSize));
            },
            get paginatedProjects() {
                if (this.page > this.totalPages) {
                    this.page = this.totalPages;
                }

                const start = (this.page - 1) * this.pageSize;
                return this.filteredProjects.slice(start, start + this.pageSize);
            },
            get rangeStart() {
                return this.filteredProjects.length === 0 ? 0 : ((this.page - 1) * this.pageSize) + 1;
            },
            get rangeEnd() {
                return Math.min(this.page * this.pageSize, this.filteredProjects.length);
            },
            setViewMode(mode) {
                this.viewMode = mode;
                this.page = 1;
                this.$wire.saveListView('projects', mode);
            },
            previousPage() {
                this.page = Math.max(1, this.page - 1);
            },
            nextPage() {
                this.page = Math.min(this.totalPages, this.page + 1);
            },
        };
    }
</script>
