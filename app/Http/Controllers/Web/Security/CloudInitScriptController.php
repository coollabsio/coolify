<?php

namespace App\Http\Controllers\Web\Security;

use App\Actions\CloudInitScript\DeleteCloudInitScript;
use App\Actions\CloudInitScript\SaveCloudInitScript;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Security\Concerns\AnswersWithSecurityPage;
use App\Models\CloudInitScript;
use App\Support\SecurityLayout;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Validator;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the cloud-init script list (Livewire\Security\CloudInitScripts with its "New script"
 * form Livewire\Security\CloudInitScriptForm and the edit dialog of each script) and of the script page
 * (Livewire\Security\CloudInitScript\Show). Like the Livewire pages, the list sends the content of each script that
 * the user can view.
 */
class CloudInitScriptController extends Controller
{
    use AnswersWithSecurityPage;

    /**
     * @param  array<string, string>  $errors  the field errors of the form that was sent
     */
    public function index(array $errors = []): Response
    {
        $this->authorize('viewAny', CloudInitScript::class);

        // Livewire CloudInitScripts::loadScripts(): scripts from before the uuid column get one.
        CloudInitScript::ownedByCurrentTeam()
            ->whereNull('uuid')
            ->get()
            ->each(function (CloudInitScript $script): void {
                $script->forceFill(['uuid' => new_public_id()])->save();
            });

        $canCreate = Gate::allows('create', CloudInitScript::class);
        $props = [
            'title' => 'Cloud-Init Scripts | Coolify',
            ...SecurityLayout::props(),
            'scripts' => CloudInitScript::ownedByCurrentTeam()->orderBy('created_at', 'desc')->get()
                ->filter(fn (CloudInitScript $script): bool => Gate::allows('view', $script))
                ->map(fn (CloudInitScript $script): array => [
                    ...$this->scriptData($script),
                    'updatedAgo' => $script->updated_at->diffForHumans(),
                ])
                ->values()
                ->all(),
            'create' => $canCreate ? [
                // CreatesInMountedTeam: the form creates the script only in the team that it was opened for.
                'teamId' => currentTeam()?->id,
                'url' => route('security.cloud-init-scripts.store', absolute: false),
            ] : null,
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Security/CloudInitScripts', $props);
    }

    /**
     * @param  array<string, string>  $errors
     */
    public function show(string $cloud_init_script_uuid, array $errors = []): Response
    {
        $script = $this->script($cloud_init_script_uuid);
        $props = [
            'title' => $script->name.' | Cloud-Init Scripts | Coolify',
            ...SecurityLayout::props(),
            'script' => $this->scriptData($script),
        ];
        if ($errors !== []) {
            $props['errors'] = $errors;
        }

        return Inertia::render('Security/CloudInitScript', $props);
    }

    /**
     * Livewire CloudInitScriptForm::save() without a script: field errors show below their fields, the new script
     * closes the dialog (`scriptSaved` flash).
     */
    public function store(Request $request): Response
    {
        $input = $this->input($request);
        $validator = Validator::make($input, SaveCloudInitScript::rules(), SaveCloudInitScript::messages());
        $this->keepPageUrl($request, 'security.cloud-init-scripts');
        if ($validator->fails()) {
            return $this->index($this->firstErrors($validator->errors()->messages()));
        }

        try {
            $this->authorize('create', CloudInitScript::class);
            $teamId = currentTeam()?->id;
            if ($teamId === null || (int) $request->input('teamId') !== $teamId) {
                throw new \RuntimeException('You switched to another team after this page was opened. Nothing was created. Reload the page and try again.');
            }
            SaveCloudInitScript::run(null, $input['name'], $input['script'], $teamId);
        } catch (\Throwable $e) {
            $this->flashToast('error', e($this->errorMessage($e)));

            return $this->index();
        }

        Inertia::flash('scriptSaved', true);
        $this->flashToast('success', 'Cloud-init script created successfully.');

        return $this->index();
    }

    /**
     * Livewire CloudInitScript\Show::save(), from the edit dialog of the list (`from=list`) or from the script page.
     */
    public function update(Request $request, string $script_uuid): Response
    {
        $script = $this->script($script_uuid);
        $this->authorize('update', $script);
        $fromList = $request->input('from') === 'list';
        $fromList
            ? $this->keepPageUrl($request, 'security.cloud-init-scripts')
            : $this->keepPageUrl($request, 'security.cloud-init-scripts.show', ['cloud_init_script_uuid' => $script->uuid]);

        $input = $this->input($request);
        $validator = Validator::make($input, SaveCloudInitScript::rules(), SaveCloudInitScript::messages());
        if ($validator->fails()) {
            $errors = $this->firstErrors($validator->errors()->messages());

            return $fromList ? $this->index($errors) : $this->show($script->uuid, $errors);
        }

        SaveCloudInitScript::run($script, $input['name'], $input['script'], $script->team_id);

        Inertia::flash('scriptSaved', true);
        $this->flashToast('success', 'Cloud-init script updated successfully.');

        return $fromList ? $this->index() : $this->show($script->uuid);
    }

    /**
     * Livewire CloudInitScript\Show::delete() (components/ui/ModalConfirmation.svelte contract): the edit dialog of
     * the list closes and the list reloads, the script page opens the list.
     */
    public function destroy(Request $request, string $script_uuid): JsonResponse
    {
        $script = $this->script($script_uuid);
        $this->authorize('delete', $script);

        DeleteCloudInitScript::run($script, $script->team_id);

        return response()->json($request->input('from') === 'list'
            ? []
            : ['redirect' => route('security.cloud-init-scripts', absolute: false)]);
    }

    /**
     * Livewire Show::mount(): 404 for a script of another team, 403 without `view`.
     */
    private function script(string $uuid): CloudInitScript
    {
        $script = CloudInitScript::ownedByCurrentTeam()->whereUuid($uuid)->first();
        abort_if($script === null, 404);
        abort_unless(Gate::allows('view', $script), 403, 'You do not have permission to view this cloud-init script.');

        return $script;
    }

    /**
     * @return array{uuid: string, name: string, script: string, canUpdate: bool, canDelete: bool, urls: array{show: string, update: string, delete: string}}
     */
    private function scriptData(CloudInitScript $script): array
    {
        return [
            'uuid' => $script->uuid,
            'name' => $script->name,
            'script' => (string) $script->script,
            'canUpdate' => Gate::allows('update', $script),
            'canDelete' => Gate::allows('delete', $script),
            'urls' => [
                'show' => route('security.cloud-init-scripts.show', ['cloud_init_script_uuid' => $script->uuid], absolute: false),
                'update' => route('security.cloud-init-scripts.update', ['script_uuid' => $script->uuid], absolute: false),
                'delete' => route('security.cloud-init-scripts.destroy', ['script_uuid' => $script->uuid], absolute: false),
            ],
        ];
    }

    /**
     * @return array{name: mixed, script: mixed}
     */
    private function input(Request $request): array
    {
        return ['name' => $request->input('name'), 'script' => $request->input('script')];
    }
}
