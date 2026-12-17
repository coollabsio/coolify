<?php

namespace App\Livewire\Project\Resource;

use App\Actions\Project\NewResource\CreatePendingResource;
use App\Rules\DockerImageFormat;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Support\Facades\Validator;
use Livewire\Attributes\Locked;
use Livewire\Component;

class Create extends Component
{
    use AuthorizesRequests;

    public $type;

    #[Locked]
    public $project;

    #[Locked]
    public ?string $pendingType = null;

    #[Locked]
    public $environment = null;

    #[Locked]
    public $destination = null;

    #[Locked]
    public ?string $databaseImage = null;

    /**
     * The user chose this resource on a Coolify page, so the page creates it as soon as it loads.
     * Any other link to this page only shows the resource and waits for the user to confirm it.
     */
    #[Locked]
    public bool $createOnLoad = false;

    public const CHOSEN_CREATION_SESSION_KEY = 'resource_creation_chosen';

    /**
     * Remember the resource that the user chose on the select page or in the global search.
     *
     * @param  array<string, mixed>  $parameters  The route parameters and the query of the create page.
     */
    public static function rememberChosenCreation(array $parameters): void
    {
        session([self::CHOSEN_CREATION_SESSION_KEY => self::creationKey($parameters)]);
    }

    /**
     * @param  array<string, mixed>  $parameters
     * @return array<string, string>
     */
    public static function creationKey(array $parameters): array
    {
        return collect(['project_uuid', 'environment_uuid', 'type', 'destination', 'database_image'])
            ->mapWithKeys(fn (string $key): array => [$key => (string) data_get($parameters, $key)])
            ->all();
    }

    public function mount()
    {
        $type = str(request()->query('type'));
        $destination_uuid = request()->query('destination');
        $database_image = request()->query('database_image');
        $chosenCreation = session()->pull(self::CHOSEN_CREATION_SESSION_KEY);
        if (filled($database_image) && Validator::make(['database_image' => $database_image], ['database_image' => new DockerImageFormat])->fails()) {
            abort(422, 'The database image format is invalid.');
        }

        $project = currentTeam()->load(['projects'])->projects->where('uuid', request()->route('project_uuid'))->first();
        if (! $project) {
            return redirect()->route('dashboard');
        }
        $this->project = $project;
        $environment = $project->load(['environments'])->environments->where('uuid', request()->route('environment_uuid'))->first();
        if (! $environment) {
            return redirect()->route('dashboard');
        }
        $this->authorize('createAnyResource', [$environment]);
        if (isset($type) && isset($destination_uuid)) {
            $destination = find_resource_destination_for_current_team($destination_uuid);
            if (! $destination) {
                return redirect()->route('dashboard');
            }

            $isDatabase = in_array($type, DATABASE_TYPES);
            // PostgreSQL and Redis (Redis or Valkey) require database_image to be explicitly set
            // If not provided, fall through to Select component for image selection
            if ($isDatabase && in_array($type->value(), ['postgresql', 'redis'], true) && ! $database_image) {
                $this->type = $type->value();

                return;
            }
            $isOneClickService = false;
            if (! $isDatabase && $type->startsWith('one-click-service-')) {
                $services = get_service_templates();
                $oneClickServiceName = resolve_service_template_key($type->after('one-click-service-')->value(), $services);
                $isOneClickService = filled(data_get($services, "$oneClickServiceName.compose"));
            }
            if ($isDatabase || $isOneClickService) {
                $this->pendingType = $type->value();
                $this->environment = $environment;
                $this->destination = $destination;
                $this->databaseImage = $database_image;
                $this->createOnLoad = $chosenCreation === self::creationKey([
                    'project_uuid' => $project->uuid,
                    'environment_uuid' => $environment->uuid,
                    'type' => $type->value(),
                    'destination' => $destination_uuid,
                    'database_image' => $database_image,
                ]);

                return;
            }
            $this->type = $type->value();
        }
    }

    /**
     * Runs when the page loads. It creates only a resource that the user chose on a Coolify page.
     */
    public function createChosenResource()
    {
        if (! $this->createOnLoad) {
            return null;
        }

        return $this->createResource();
    }

    public function createResource()
    {
        if (! $this->pendingType) {
            return;
        }
        $action = CreatePendingResource::make();
        $action->authorizeCreation($this->project, $this->environment, $this->destination);
        $pendingType = $this->pendingType;
        $this->pendingType = null;
        $this->createOnLoad = false;

        return redirect($action->create($pendingType, $this->project, $this->environment, $this->destination, $this->databaseImage));
    }

    public function render()
    {
        return view('livewire.project.resource.create', CreatePendingResource::describe($this->pendingType));
    }
}
