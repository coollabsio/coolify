<?php

namespace App\Livewire;

use App\Actions\Project\NewResource\CreatePendingResource;
use App\Actions\Search\BuildCreatableItems;
use App\Actions\Search\BuildSearchIndex;
use App\Actions\Search\ResourceCreationTargets;
use App\Enums\NodeDatabaseType;
use App\Models\GithubApp;
use App\Models\Node;
use App\Models\NodeCluster;
use App\Services\Access\AccessResolver;
use Illuminate\Support\Facades\Gate;
use Livewire\Component;

class GlobalSearch extends Component
{
    public $searchQuery = '';

    private $previousTrimmedQuery = '';

    public $isModalOpen = false;

    public $searchResults = [];

    public $allSearchableItems = [];

    public $isCreateMode = false;

    public $creatableItems = [];

    public $autoOpenResource = null;

    // Resource selection state
    public $isSelectingResource = false;

    public $selectedResourceType = null;

    public $loadingServers = false;

    public $loadingProjects = false;

    public $loadingEnvironments = false;

    public $availableServers = [];

    public $availableProjects = [];

    public $availableEnvironments = [];

    public $selectedServerId = null;

    /**
     * The clusters and cluster servers that the selected type can run on, listed with the Docker servers.
     *
     * @var list<array{kind: string, uuid: string, name: string, description: string}>
     */
    public $availableClusterTargets = [];

    /** @var array{cluster?: string, server?: string}|null The chosen cluster or cluster server, instead of a Docker server. */
    public $selectedClusterTarget = null;

    public $selectedDestinationUuid = null;

    public $selectedProjectUuid = null;

    public $selectedEnvironmentUuid = null;

    public $availableDestinations = [];

    public $loadingDestinations = false;

    public function mount()
    {
        $this->searchQuery = '';
        $this->isModalOpen = false;
        $this->searchResults = [];
        $this->allSearchableItems = [];
        $this->isCreateMode = false;
        $this->creatableItems = [];
        $this->autoOpenResource = null;
        $this->isSelectingResource = false;
    }

    public function openSearchModal()
    {
        $this->isModalOpen = true;
        $this->loadSearchableItems();
        $this->loadCreatableItems();
        $this->dispatch('search-modal-opened');
    }

    public function closeSearchModal()
    {
        $this->isModalOpen = false;
        $this->searchQuery = '';
        $this->previousTrimmedQuery = '';
        $this->searchResults = [];
    }

    public static function getCacheKey($teamId)
    {
        return BuildSearchIndex::cacheKey((int) $teamId);
    }

    public static function clearTeamCache($teamId)
    {
        BuildSearchIndex::clearTeamCache((int) $teamId);
    }

    public function updatedSearchQuery()
    {
        $trimmedQuery = trim($this->searchQuery);

        // If only spaces were added/removed, don't trigger a search
        if ($trimmedQuery === $this->previousTrimmedQuery) {
            return;
        }

        $this->previousTrimmedQuery = $trimmedQuery;

        // If search query is empty, just clear results without processing
        if (empty($trimmedQuery)) {
            $this->searchResults = [];
            $this->isCreateMode = false;
            $this->creatableItems = [];
            $this->autoOpenResource = null;
            $this->isSelectingResource = false;
            $this->cancelResourceSelection();

            return;
        }

        $query = strtolower($trimmedQuery);

        // Reset keyboard navigation index
        $this->dispatch('reset-selected-index');

        // Only enter create mode if query is exactly "new" or starts with "new " (space after)
        if ($query === 'new' || str_starts_with($query, 'new ')) {
            $this->isCreateMode = true;
            $this->loadCreatableItems();

            // Check for sub-commands like "new project", "new server", etc.
            $detectedType = $this->detectSpecificResource($query);
            if ($detectedType) {
                $this->navigateToResource($detectedType);
            } else {
                // If no specific resource detected, reset selection state
                $this->cancelResourceSelection();
            }

            // Also search for existing resources that match the query
            // This allows users to find resources with "new" in their name
            $this->search();
        } else {
            $this->isCreateMode = false;
            $this->creatableItems = [];
            $this->autoOpenResource = null;
            $this->isSelectingResource = false;
            $this->search();
        }
    }

    private function detectSpecificResource(string $query): ?string
    {
        // Map of keywords to resource types - order matters for multi-word matches
        $resourceMap = [
            // Quick Actions
            'new project' => 'project',
            'new server' => 'server',
            'new cluster server' => 'cluster-server',
            'new team' => 'team',
            'new storage' => 'storage',
            'new s3' => 'storage',
            'new private key' => 'private-key',
            'new privatekey' => 'private-key',
            'new key' => 'private-key',
            'new github app' => 'source',
            'new github' => 'source',
            'new source' => 'source',
            'new canvas' => 'canvas',

            // Applications - Git-based
            'new public' => 'public',
            'new public git' => 'public',
            'new public repo' => 'public',
            'new public repository' => 'public',
            'new private github' => 'private-gh-app',
            'new private gh' => 'private-gh-app',
            'new private gitea' => 'private-gitea-app',
            'new gitea' => 'private-gitea-app',
            'new private deploy' => 'private-deploy-key',
            'new deploy key' => 'private-deploy-key',

            // Applications - Docker-based
            'new dockerfile' => 'dockerfile',
            'new docker compose' => 'docker-compose-empty',
            'new compose' => 'docker-compose-empty',
            'new docker image' => 'docker-image',
            'new image' => 'docker-image',

            // Databases
            'new postgresql' => 'postgresql',
            'new postgres' => 'postgresql',
            'new mysql' => 'mysql',
            'new mariadb' => 'mariadb',
            'new redis' => 'redis',
            'new valkey' => 'redis',
            'new keydb' => 'keydb',
            'new dragonfly' => 'dragonfly',
            'new sqlite' => 'sqlite',
            'new mongodb' => 'mongodb',
            'new mongo' => 'mongodb',
            'new clickhouse' => 'clickhouse',
            'new influxdb' => 'influxdb',
            'new influx' => 'influxdb',
        ];

        foreach ($resourceMap as $command => $type) {
            if ($query === $command) {
                // Check if user has permission for this resource type
                if ($this->canCreateResource($type)) {
                    return $type;
                }
            }
        }

        return null;
    }

    private function canCreateResource(string $type): bool
    {
        $user = auth()->user();

        // Quick Actions
        if (in_array($type, ['server', 'storage', 'private-key'])) {
            return $user->isAdmin() || $user->isOwner();
        }

        if ($type === 'team') {
            return true;
        }

        if ($type === 'cluster-server') {
            return nodesEnabled() && $user->can('create', Node::class) && app(AccessResolver::class)->coversWholeTeam($user, $user->currentTeam()->id);
        }

        if ($type === 'source') {
            return $user->can('create', GithubApp::class);
        }

        // Applications, Databases, Services, and other resources
        if (in_array($type, [
            'project',
            // Applications
            'public', 'private-gh-app', 'private-gitea-app', 'private-deploy-key',
            'dockerfile', 'docker-compose-empty', 'docker-image',
            // Databases
            'postgresql', 'mysql', 'mariadb', 'redis', 'keydb',
            'dragonfly', 'mongodb', 'clickhouse', 'influxdb', 'sqlite',
        ]) || str_starts_with($type, 'one-click-service-')) {
            return $user->can('createAnyResource');
        }

        return false;
    }

    private function loadSearchableItems()
    {
        $this->allSearchableItems = BuildSearchIndex::run(auth()->user());
    }

    private function search()
    {
        if (strlen($this->searchQuery) < 1) {
            $this->searchResults = [];

            return;
        }

        $query = strtolower($this->searchQuery);

        // Detect resource category queries
        $categoryMapping = [
            'server' => ['server', 'type' => 'server'],
            'servers' => ['server', 'type' => 'server'],
            'app' => ['application', 'type' => 'application'],
            'apps' => ['application', 'type' => 'application'],
            'application' => ['application', 'type' => 'application'],
            'applications' => ['application', 'type' => 'application'],
            'db' => ['database', 'type' => 'standalone-postgresql'],
            'database' => ['database', 'type' => 'standalone-postgresql'],
            'databases' => ['database', 'type' => 'standalone-postgresql'],
            'service' => ['service', 'category' => 'Services'],
            'services' => ['service', 'category' => 'Services'],
            'project' => ['project', 'type' => 'project'],
            'projects' => ['project', 'type' => 'project'],
        ];

        $priorityCreatableItem = null;

        // Check if query matches a resource category
        if (isset($categoryMapping[$query])) {
            $this->loadCreatableItems();
            $mapping = $categoryMapping[$query];

            // Find the matching creatable item
            $priorityCreatableItem = collect($this->creatableItems)
                ->first(function ($item) use ($mapping) {
                    if (isset($mapping['type'])) {
                        return $item['type'] === $mapping['type'];
                    }
                    if (isset($mapping['category'])) {
                        return isset($item['category']) && $item['category'] === $mapping['category'];
                    }

                    return false;
                });

            if ($priorityCreatableItem) {
                $priorityCreatableItem['is_creatable_suggestion'] = true;
            }
        }

        // Search for matching creatable resources to show as suggestions (if no priority item)
        if (! $priorityCreatableItem) {
            $this->loadCreatableItems();

            // Search in regular creatable items (apps, databases, quick actions)
            $creatableSuggestions = collect($this->creatableItems)
                ->filter(function ($item) use ($query) {
                    $searchText = strtolower($item['name'].' '.$item['description'].' '.($item['type'] ?? ''));

                    // Use word boundary matching to avoid substring matches (e.g., "wordpress" shouldn't match "classicpress")
                    return preg_match('/\b'.preg_quote($query, '/').'/i', $searchText);
                })
                ->map(function ($item) use ($query) {
                    // Calculate match priority: name > type > description
                    $name = strtolower($item['name']);
                    $type = strtolower($item['type'] ?? '');
                    $description = strtolower($item['description']);

                    if (preg_match('/\b'.preg_quote($query, '/').'/i', $name)) {
                        $item['match_priority'] = 1;
                    } elseif (preg_match('/\b'.preg_quote($query, '/').'/i', $type)) {
                        $item['match_priority'] = 2;
                    } else {
                        $item['match_priority'] = 3;
                    }

                    $item['is_creatable_suggestion'] = true;

                    return $item;
                });

            // Also search in services (loaded on-demand)
            $serviceSuggestions = collect($this->services)
                ->filter(function ($item) use ($query) {
                    $searchText = strtolower($item['name'].' '.$item['description'].' '.($item['type'] ?? ''));

                    return preg_match('/\b'.preg_quote($query, '/').'/i', $searchText);
                })
                ->map(function ($item) use ($query) {
                    // Calculate match priority: name > type > description
                    $name = strtolower($item['name']);
                    $type = strtolower($item['type'] ?? '');
                    $description = strtolower($item['description']);

                    if (preg_match('/\b'.preg_quote($query, '/').'/i', $name)) {
                        $item['match_priority'] = 1;
                    } elseif (preg_match('/\b'.preg_quote($query, '/').'/i', $type)) {
                        $item['match_priority'] = 2;
                    } else {
                        $item['match_priority'] = 3;
                    }

                    $item['is_creatable_suggestion'] = true;

                    return $item;
                });

            // Merge and sort all suggestions
            $creatableSuggestions = $creatableSuggestions
                ->merge($serviceSuggestions)
                ->sortBy('match_priority')
                ->take(10)
                ->values()
                ->toArray();
        } else {
            $creatableSuggestions = [];
        }

        // Case-insensitive search in existing resources
        $existingResults = collect($this->allSearchableItems)
            ->filter(function ($item) use ($query) {
                // Use word boundary matching to avoid substring matches (e.g., "wordpress" shouldn't match "classicpress")
                return preg_match('/\b'.preg_quote($query, '/').'/i', $item['search_text']);
            })
            ->map(function ($item) use ($query) {
                // Calculate match priority: name > type > description
                $name = strtolower($item['name'] ?? '');
                $type = strtolower($item['type'] ?? '');
                $description = strtolower($item['description'] ?? '');

                if (preg_match('/\b'.preg_quote($query, '/').'/i', $name)) {
                    $item['match_priority'] = 1;
                } elseif (preg_match('/\b'.preg_quote($query, '/').'/i', $type)) {
                    $item['match_priority'] = 2;
                } else {
                    $item['match_priority'] = 3;
                }

                return $item;
            })
            ->sortBy('match_priority')
            ->take(20)
            ->values()
            ->toArray();

        // Merge results: existing resources first, then priority create item, then other creatable suggestions
        $results = [];

        // If we have existing results, show them first
        $results = array_merge($results, $existingResults);

        // Then show the priority "Create New" item (if exists)
        if ($priorityCreatableItem) {
            $results[] = $priorityCreatableItem;
        }

        // Finally show other creatable suggestions
        $results = array_merge($results, $creatableSuggestions);

        $this->searchResults = $results;
    }

    private function loadCreatableItems()
    {
        $this->creatableItems = BuildCreatableItems::run(auth()->user());
    }

    public function navigateToResource($type)
    {
        if ($type === 'server') {
            $this->dispatch('closeSearchModal');

            return redirectRoute($this, 'server.create');
        }

        // Find the item by type - check regular items first, then services
        $item = collect($this->creatableItems)->firstWhere('type', $type);

        if (! $item) {
            $item = collect($this->services)->firstWhere('type', $type);
        }

        if (! $item) {
            return;
        }

        // If it has a route, it's a page-based quick action
        if (isset($item['route'])) {
            $this->dispatch('closeSearchModal');

            return redirectRoute($this, $item['route']);
        }

        // If it has a component, it's a modal-based resource
        // Close search modal and open the appropriate creation modal
        if (isset($item['component'])) {
            $this->dispatch('closeSearchModal');
            $this->dispatch('open-create-modal-'.$type);

            return;
        }

        // For applications, databases, and services, navigate to resource creation
        // with smart defaults (auto-select if only 1 server/project/environment)
        if (isset($item['resourceType'])) {
            $this->navigateToResourceCreation($type);
        }
    }

    private function navigateToResourceCreation($type)
    {
        // Start the selection flow
        $this->selectedResourceType = $type;
        $this->isSelectingResource = true;

        // Clear search query to show selection UI instead of creatable items
        $this->searchQuery = '';

        // Reset selections
        $this->selectedServerId = null;
        $this->selectedClusterTarget = null;
        $this->selectedDestinationUuid = null;
        $this->selectedProjectUuid = null;
        $this->selectedEnvironmentUuid = null;

        // Start loading servers first (in order: servers -> destinations -> projects -> environments)
        $this->loadServers();
    }

    public function loadServers()
    {
        if (! auth()->user()->can('createAnyResource')) {
            return;
        }
        $this->loadingServers = true;
        $this->availableServers = ResourceCreationTargets::make()->servers()['items'];
        $this->availableClusterTargets = $this->clusterTargets();
        $this->loadingServers = false;

        // Auto-select if only one server, and no cluster can be chosen instead
        if (count($this->availableServers) === 1 && $this->availableClusterTargets === []) {
            $this->selectServer($this->availableServers[0]['id']);
        }
    }

    /**
     * The clusters and their servers for the selected type, like the target step of the New Resource page:
     * only types that run on clusters, servers where the user may place resources, on a ready network.
     *
     * @return list<array{kind: string, uuid: string, name: string, description: string}>
     */
    private function clusterTargets(): array
    {
        $type = (string) $this->selectedResourceType;
        $runsOnClusters = in_array($type, ['docker-image', 'public', 'private-gh-app', 'private-gitlab-app', 'private-gitea-app', 'private-deploy-key', 'dockerfile'], true)
            || NodeDatabaseType::tryFrom($type) !== null || str_starts_with($type, 'one-click-service-');
        if (! nodesEnabled() || ! $runsOnClusters) {
            return [];
        }
        $targets = [];
        $clusters = NodeCluster::query()->where('team_id', currentTeam()->id)->orderBy('name')
            ->with(['nodes' => fn ($query) => $query->where('is_usable', true)->whereIn('role', ['worker', 'controller-worker'])->onDeployableClusterNetwork()->orderBy('name')])
            ->get();
        foreach ($clusters as $cluster) {
            $nodes = $cluster->nodes->filter(fn (Node $node): bool => Gate::allows('placeResource', $node));
            if ($nodes->isEmpty()) {
                continue;
            }
            $targets[] = ['kind' => 'cluster', 'uuid' => $cluster->uuid, 'name' => $cluster->name, 'description' => 'Cluster · Coolify picks the server'];
            foreach ($nodes as $node) {
                $targets[] = ['kind' => 'server', 'uuid' => $node->uuid, 'name' => $node->name, 'description' => 'Server of cluster '.$cluster->name];
            }
        }

        return $targets;
    }

    public function selectClusterTarget(string $kind, string $uuid): void
    {
        $target = collect($this->clusterTargets())->first(fn (array $target): bool => $target['kind'] === $kind && $target['uuid'] === $uuid);
        if ($target === null) {
            $this->dispatch('error', message: 'This target is not available.');

            return;
        }
        $this->selectedClusterTarget = [$kind => $uuid];
        $this->loadProjects();
    }

    public function selectServer($serverId, $shouldProgress = true)
    {
        $this->selectedServerId = $serverId;

        if ($shouldProgress) {
            $this->loadDestinations();
        }
    }

    public function loadDestinations()
    {
        if (! auth()->user()->can('createAnyResource') || $this->selectedServerId === null) {
            return;
        }
        $this->loadingDestinations = true;
        $result = ResourceCreationTargets::make()->destinations((int) $this->selectedServerId);
        $this->loadingDestinations = false;

        if (isset($result['error'])) {
            return $this->dispatch('error', message: $result['error']);
        }

        $this->availableDestinations = $result['items'];

        // Auto-select if only one destination
        if (count($this->availableDestinations) === 1) {
            $this->selectDestination($this->availableDestinations[0]['uuid']);
        }
    }

    public function selectDestination($destinationUuid, $shouldProgress = true)
    {
        $this->selectedDestinationUuid = $destinationUuid;

        if ($shouldProgress) {
            $this->loadProjects();
        }
    }

    public function loadProjects()
    {
        $this->loadingProjects = true;
        $result = ResourceCreationTargets::make()->projects();
        $this->loadingProjects = false;

        if (isset($result['error'])) {
            return $this->dispatch('error', message: $result['error']);
        }

        $this->availableProjects = $result['items'];

        // Auto-select if only one project
        if (count($this->availableProjects) === 1) {
            $this->selectProject($this->availableProjects[0]['uuid']);
        }
    }

    public function selectProject($projectUuid, $shouldProgress = true)
    {
        $this->selectedProjectUuid = $projectUuid;

        if ($shouldProgress) {
            $this->loadEnvironments();
        }
    }

    public function loadEnvironments()
    {
        $this->loadingEnvironments = true;
        $result = ResourceCreationTargets::make()->environments((string) $this->selectedProjectUuid);
        $this->loadingEnvironments = false;

        if ($result === null) {
            return;
        }

        if (isset($result['error'])) {
            return $this->dispatch('error', message: $result['error']);
        }

        $this->availableEnvironments = $result['items'];

        // Auto-select if only one environment
        if (count($this->availableEnvironments) === 1) {
            $this->selectEnvironment($this->availableEnvironments[0]['uuid']);
        }
    }

    public function selectEnvironment($environmentUuid, $shouldProgress = true)
    {
        $this->selectedEnvironmentUuid = $environmentUuid;

        if ($shouldProgress) {
            $this->completeResourceCreation();
        }
    }

    private function completeResourceCreation()
    {
        if ($this->selectedClusterTarget !== null && $this->selectedProjectUuid && $this->selectedEnvironmentUuid && $this->selectedResourceType) {
            $parameters = [
                'project_uuid' => $this->selectedProjectUuid,
                'environment_uuid' => $this->selectedEnvironmentUuid,
                'type' => $this->selectedResourceType,
                ...$this->selectedClusterTarget,
            ];
            CreatePendingResource::rememberChosenCreation($parameters);

            return redirectRoute($this, 'project.resource.create', $parameters);
        }
        // All selections made - navigate to resource creation
        if ($this->selectedProjectUuid && $this->selectedEnvironmentUuid && $this->selectedResourceType && $this->selectedServerId !== null && $this->selectedDestinationUuid) {
            $parameters = ResourceCreationTargets::make()->choose(
                auth()->user(),
                (string) $this->selectedResourceType,
                (int) $this->selectedServerId,
                (string) $this->selectedDestinationUuid,
                (string) $this->selectedProjectUuid,
                (string) $this->selectedEnvironmentUuid,
            );

            if ($parameters === null) {
                $this->dispatch('error', ResourceCreationTargets::CHOICE_NOT_FOUND_MESSAGE);

                return;
            }
            redirectRoute($this, 'project.resource.create', $parameters);
        }
    }

    public function cancelResourceSelection()
    {
        $this->isSelectingResource = false;
        $this->selectedResourceType = null;
        $this->selectedServerId = null;
        $this->selectedDestinationUuid = null;
        $this->selectedProjectUuid = null;
        $this->selectedEnvironmentUuid = null;
        $this->availableServers = [];
        $this->availableClusterTargets = [];
        $this->selectedClusterTarget = null;
        $this->availableDestinations = [];
        $this->availableProjects = [];
        $this->availableEnvironments = [];
        $this->autoOpenResource = null;
    }

    public function goBack()
    {
        // From Environment Selection → go back to Project (if multiple) or further
        if ($this->selectedProjectUuid !== null) {
            $this->selectedProjectUuid = null;
            $this->selectedEnvironmentUuid = null;
            if (count($this->availableProjects) > 1) {
                return; // Stop here - user can choose a project
            }
        }

        // From Project Selection after a cluster target → go back to the target list
        if ($this->selectedClusterTarget !== null) {
            $this->selectedClusterTarget = null;
            $this->selectedProjectUuid = null;
            $this->selectedEnvironmentUuid = null;

            return;
        }

        // From Project Selection → go back to Destination (if multiple) or further
        if ($this->selectedDestinationUuid !== null) {
            $this->selectedDestinationUuid = null;
            $this->selectedProjectUuid = null;
            $this->selectedEnvironmentUuid = null;
            if (count($this->availableDestinations) > 1) {
                return; // Stop here - user can choose a destination
            }
        }

        // From Destination Selection → go back to Server (if multiple) or cancel
        if ($this->selectedServerId !== null) {
            $this->selectedServerId = null;
            $this->selectedDestinationUuid = null;
            $this->selectedProjectUuid = null;
            $this->selectedEnvironmentUuid = null;
            if (count($this->availableServers) > 1 || $this->availableClusterTargets !== []) {
                return; // Stop here - user can choose a server
            }
        }

        // All previous steps were auto-selected, cancel entirely
        $this->cancelResourceSelection();
    }

    public function getFilteredCreatableItemsProperty()
    {
        $query = strtolower(trim($this->searchQuery));

        // Check if query matches a category keyword
        $categoryKeywords = ['server', 'servers', 'app', 'apps', 'application', 'applications', 'db', 'database', 'databases', 'service', 'services', 'project', 'projects'];
        if (in_array($query, $categoryKeywords)) {
            return $this->filterCreatableItemsByCategory($query);
        }

        // Extract search term - everything after "new "
        if (str_starts_with($query, 'new ')) {
            $searchTerm = trim(substr($query, strlen('new ')));

            if (empty($searchTerm)) {
                return $this->creatableItems;
            }

            // Filter items by name or description
            return collect($this->creatableItems)->filter(function ($item) use ($searchTerm) {
                $searchText = strtolower($item['name'].' '.$item['description'].' '.$item['category']);

                return str_contains($searchText, $searchTerm);
            })->values()->toArray();
        }

        return $this->creatableItems;
    }

    private function filterCreatableItemsByCategory($categoryKeyword)
    {
        // Map keywords to category names
        $categoryMap = [
            'server' => 'Quick Actions',
            'servers' => 'Quick Actions',
            'app' => 'Applications',
            'apps' => 'Applications',
            'application' => 'Applications',
            'applications' => 'Applications',
            'db' => 'Databases',
            'database' => 'Databases',
            'databases' => 'Databases',
            'service' => 'Services',
            'services' => 'Services',
            'project' => 'Applications',
            'projects' => 'Applications',
        ];

        $category = $categoryMap[$categoryKeyword] ?? null;

        if (! $category) {
            return [];
        }

        return collect($this->creatableItems)
            ->filter(fn ($item) => $item['category'] === $category)
            ->values()
            ->toArray();
    }

    public function getSelectedResourceNameProperty()
    {
        if (! $this->selectedResourceType) {
            return null;
        }

        // Load creatable items if not loaded yet
        if (empty($this->creatableItems)) {
            $this->loadCreatableItems();
        }

        // Find the item by type - check regular items first, then services
        $item = collect($this->creatableItems)->firstWhere('type', $this->selectedResourceType);

        if (! $item) {
            $item = collect($this->services)->firstWhere('type', $this->selectedResourceType);
        }

        return $item ? $item['name'] : null;
    }

    public function getServicesProperty()
    {
        return BuildCreatableItems::services(auth()->user());
    }

    public function render()
    {
        return view('livewire.global-search');
    }
}
