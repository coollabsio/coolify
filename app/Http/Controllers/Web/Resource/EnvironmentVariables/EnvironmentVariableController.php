<?php

namespace App\Http\Controllers\Web\Resource\EnvironmentVariables;

use App\Actions\EnvironmentVariable\AddEnvironmentVariable;
use App\Actions\EnvironmentVariable\DeleteEnvironmentVariable;
use App\Actions\EnvironmentVariable\LockEnvironmentVariable;
use App\Actions\EnvironmentVariable\SyncDevViewEnvironmentVariables;
use App\Actions\EnvironmentVariable\UpdateEnvironmentVariable;
use App\Actions\EnvironmentVariable\UpdateEnvironmentVariableAvailability;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Resource\Sections\EnvironmentVariablesSection;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Support\ValidationPatterns;
use App\Traits\AuditsApplicationSettings;
use App\Traits\HasSecretManagerAutocomplete;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;

/**
 * The mutations of the "Environment variables" section (Sections\EnvironmentVariablesSection), with the abilities of
 * the Livewire methods: All (settings, add, developer view: manageEnvironment on the resource), Show (values and copy:
 * view on the variable, values only with viewSensitive and never for locked variables; update, lock, Compose default:
 * update; delete: delete), ShowHardcoded::copyValue (update on the resource), and the vault key autocomplete
 * (HasSecretManagerAutocomplete: update on the resource, cached and rate limited).
 */
class EnvironmentVariableController extends Controller
{
    use AuditsApplicationSettings;
    use HasSecretManagerAutocomplete {
        fetchSecretManagerKeys as private fetchKeysOfResource;
    }

    private ?Model $autocompleteResource = null;

    public static function routes(string $type): void
    {
        $name = "project.{$type}.environment-variables";
        Route::post('/environment-variables/settings', [self::class, 'settings'])->name("{$name}.settings");
        Route::post('/environment-variables/add', [self::class, 'add'])->name("{$name}.add");
        Route::post('/environment-variables/bulk', [self::class, 'bulk'])->name("{$name}.bulk");
        Route::post('/environment-variables/availability', [self::class, 'availability'])->name("{$name}.availability");
        Route::post('/environment-variables/hardcoded-copy', [self::class, 'hardcodedCopy'])->name("{$name}.hardcoded-copy");
        Route::post('/environment-variables/vault-keys', [self::class, 'vaultKeys'])->name("{$name}.vault-keys");
        Route::post('/environment-variables/{environment_variable}/values', [self::class, 'values'])->whereNumber('environment_variable')->name("{$name}.values");
        Route::post('/environment-variables/{environment_variable}/copy', [self::class, 'copy'])->whereNumber('environment_variable')->name("{$name}.copy");
        Route::post('/environment-variables/{environment_variable}/update', [self::class, 'update'])->whereNumber('environment_variable')->name("{$name}.update");
        Route::post('/environment-variables/{environment_variable}/lock', [self::class, 'lock'])->whereNumber('environment_variable')->name("{$name}.lock");
        Route::post('/environment-variables/{environment_variable}/delete', [self::class, 'delete'])->whereNumber('environment_variable')->name("{$name}.delete");
        Route::post('/environment-variables/{environment_variable}/compose-default', [self::class, 'composeDefault'])->whereNumber('environment_variable')->name("{$name}.compose-default");
    }

    /**
     * All::instantSave(), All::saveCoolifyDefaultVariables(), All::saveLogRedactionSetting().
     */
    public function settings(Request $request): JsonResponse
    {
        $resource = self::resource($request);
        $this->authorize('manageEnvironment', $resource);
        $this->authorize('update', $resource);
        $validated = $request->validate([
            'setting' => ['required', 'string', 'in:is_env_sorting_enabled,use_build_secrets,include_coolify_default_variables,redact_all_env_values_in_logs'],
            'value' => ['required', 'boolean'],
        ]);
        $value = (bool) $validated['value'];

        switch ($validated['setting']) {
            case 'is_env_sorting_enabled':
            case 'use_build_secrets':
                if ($resource instanceof NodeWorkload) {
                    // A cluster build always uses build secrets, so only the order applies.
                    abort_unless($validated['setting'] === 'is_env_sorting_enabled', 422);
                    $resource->is_env_sorting_enabled = $value;
                    $resource->save();

                    return SectionResponse::success('Environment variable settings updated.');
                }
                $resource->settings->{$validated['setting']} = $value;
                if ($resource instanceof Application) {
                    $this->saveApplicationSettingsWithAudit($resource);
                } else {
                    $resource->settings->save();
                }

                return SectionResponse::success('Environment variable settings updated.');
            case 'include_coolify_default_variables':
                if ($resource instanceof Application) {
                    $resource->settings->include_coolify_default_variables = $value;
                    $this->saveApplicationSettingsWithAudit($resource);
                } else {
                    $resource->include_coolify_default_variables = $value;
                    $resource->save();
                }

                return SectionResponse::success('Environment variable settings updated.');
            default:
                if ($resource instanceof Application) {
                    $resource->settings->redact_all_env_values_in_logs = $value;
                    $this->saveApplicationSettingsWithAudit($resource);
                } elseif (method_exists($resource, 'redactsAllEnvValuesInLogs')) {
                    $resource->redact_all_env_values_in_logs = $value;
                    $resource->save();
                } else {
                    return SectionResponse::toasts([]);
                }

                return SectionResponse::success('Log redaction setting updated.');
        }
    }

    /**
     * Add::submit() (validation) and All::submit($data) (manageEnvironment, AddEnvironmentVariable).
     */
    public function add(Request $request): JsonResponse
    {
        $resource = self::resource($request);
        $this->authorize('manageEnvironment', $resource);
        $request->merge(['key' => ValidationPatterns::normalizeEnvironmentVariableKey((string) $request->input('key', ''))]);
        $validated = $request->validate([
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'nullable|string',
            'is_multiline' => 'required|boolean',
            'is_literal' => 'required|boolean',
            'is_runtime' => 'required|boolean',
            'is_buildtime' => 'required|boolean',
            'comment' => 'nullable|string|max:256',
            'copy_value_to_preview' => 'nullable|boolean',
            'is_preview' => 'nullable|boolean',
        ], ValidationPatterns::environmentVariableKeyMessages('key'), [
            'key' => 'key', 'value' => 'value', 'is_multiline' => 'multiline', 'is_literal' => 'literal',
            'is_runtime' => 'runtime', 'is_buildtime' => 'buildtime', 'comment' => 'comment',
        ]);
        // Add::submit(): only an application that copies production values to new preview variables lets one opt out.
        $showPreview = EnvironmentVariablesSection::table($resource, $request)->showPreview();
        $copyValueToPreview = EnvironmentVariablesSection::canLeavePreviewValueEmpty($resource, $showPreview)
            ? (bool) ($validated['copy_value_to_preview'] ?? true)
            : null;

        // Add: only a Git cluster application chooses the environment of a new variable.
        $isPreview = $showPreview && $resource instanceof NodeWorkload && (bool) ($validated['is_preview'] ?? false);

        try {
            [$type, $message] = AddEnvironmentVariable::run($resource, [...$validated, 'value' => $validated['value'] ?? null, 'is_preview' => $isPreview, 'copy_value_to_preview' => $copyValueToPreview]);
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::toasts([[$type, $type === 'success' ? 'Success' : 'Error', $message]], ['saved' => $type === 'success']);
    }

    /**
     * All::submit() of the developer view: parse first (an invalid "# coolify:" line changes nothing), then save.
     */
    public function bulk(Request $request): JsonResponse
    {
        $resource = self::resource($request);
        $this->authorize('manageEnvironment', $resource);
        $validated = $request->validate([
            'variables' => ['nullable', 'string'],
            'variablesPreview' => ['nullable', 'string'],
        ]);
        $withPreview = EnvironmentVariablesSection::table($resource, $request)->showPreview();

        try {
            $variables = SyncDevViewEnvironmentVariables::parse($validated['variables'] ?? null, $resource);
            $previewVariables = [];
            if ($withPreview) {
                try {
                    $previewVariables = SyncDevViewEnvironmentVariables::parse($validated['variablesPreview'] ?? null, $resource, isPreview: true);
                } catch (\InvalidArgumentException $e) {
                    throw new \InvalidArgumentException('Preview deployments: '.$e->getMessage(), previous: $e);
                }
            }
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['saved' => false]);
        }

        try {
            $messages = SyncDevViewEnvironmentVariables::run($resource, $variables, $previewVariables, $withPreview);
            SyncDevViewEnvironmentVariables::updateOrder($resource, $validated['variables'] ?? null, $validated['variablesPreview'] ?? null, $withPreview);
        } catch (\Throwable $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['saved' => false]);
        }

        return SectionResponse::toasts(
            array_map(fn (array $message): array => [$message[0], $message[0] === 'success' ? 'Success' : 'Error', $message[1]], $messages),
            ['saved' => true],
        );
    }

    /**
     * All::bulkUpdateAvailability(): build time or runtime availability of the selected variables of the resource.
     */
    public function availability(Request $request): JsonResponse
    {
        $resource = self::resource($request);
        $this->authorize('manageEnvironment', $resource);
        $validated = $request->validate([
            'field' => ['required', 'string', Rule::in(UpdateEnvironmentVariableAvailability::FIELDS)],
            'value' => ['required', 'boolean'],
            'ids' => ['required', 'array', 'max:500'],
            'ids.*' => ['integer'],
        ]);

        $result = UpdateEnvironmentVariableAvailability::run($resource, $validated['field'], (bool) $validated['value'], $validated['ids']);

        return SectionResponse::toasts(
            [[$result['type'], ucfirst($result['type']), $result['message']]],
            ['updated' => count($result['updatedIds'])],
        );
    }

    /**
     * Show::loadValues(): the value for the edit dialog. Nothing for users without viewSensitive or for locked variables.
     */
    public function values(Request $request): JsonResponse
    {
        $environmentVariable = $this->variable($request);
        $this->authorize('view', $environmentVariable);

        $hidden = $request->user()->cannot('viewSensitive', $environmentVariable) || $environmentVariable->is_shown_once;
        $environmentVariable->setAppends([]);
        $isShared = (bool) $environmentVariable->is_shared;
        $resourceable = $environmentVariable->resourceable;

        return response()->json([
            'value' => $hidden ? null : $environmentVariable->value,
            'realValue' => $hidden || ! $isShared ? null : $environmentVariable->displayRealValue(),
            'isShared' => $isShared,
            'legacyEscapingChangesValue' => is_object($resourceable)
                && method_exists($resourceable, 'legacyEscapingChangesValue')
                && $resourceable->legacyEscapingChangesValue($environmentVariable),
        ]);
    }

    /**
     * Show::copyValue(): the resolved value, never for locked variables or users without viewSensitive.
     */
    public function copy(Request $request): JsonResponse
    {
        $environmentVariable = $this->variable($request);
        $this->authorize('view', $environmentVariable);

        if ($environmentVariable->is_shown_once || $request->user()->cannot('viewSensitive', $environmentVariable)) {
            return response()->json(['value' => null]);
        }

        return response()->json(['value' => $environmentVariable->get_real_environment_variables_with_server(
            $environmentVariable->resolveReferencedValue(),
            $environmentVariable->resourceable,
            revealLockedSharedVariables: false,
            canReveal: EnvironmentVariable::sharedVariablesReadableBy($request->user()),
        )]);
    }

    /**
     * Show::submit().
     */
    public function update(Request $request): JsonResponse
    {
        $environmentVariable = $this->variable($request);
        $this->authorize('update', $environmentVariable);
        $request->validate([
            'key' => ['required', 'string'],
            'value' => ['nullable', 'string'],
            'comment' => ['nullable', 'string'],
            'newLockedValue' => ['nullable', 'string'],
            'is_multiline' => ['required', 'boolean'],
            'is_literal' => ['required', 'boolean'],
            'is_runtime' => ['required', 'boolean'],
            'is_buildtime' => ['required', 'boolean'],
            'allContainers' => ['sometimes', 'boolean'],
            'compose_services' => ['sometimes', 'array'],
            'is_file_secret' => ['sometimes', 'boolean'],
            'secret_file_uid' => ['sometimes', 'nullable', 'string'],
            'secret_file_gid' => ['sometimes', 'nullable', 'string'],
            'secret_file_mode' => ['sometimes', 'nullable', 'string'],
        ]);

        $input = $request->only(['key', 'value', 'comment', 'newLockedValue', 'is_multiline', 'is_literal', 'is_runtime', 'is_buildtime', 'allContainers', 'compose_services', 'is_file_secret', 'secret_file_uid', 'secret_file_gid', 'secret_file_mode']);
        if (array_key_exists('allContainers', $input)) {
            $input['allContainers'] = $request->boolean('allContainers');
            $input['compose_services'] = array_values((array) ($input['compose_services'] ?? []));
        }
        // The dialog of a user without viewSensitive never holds the value (Hidden): keep the stored one.
        if ($request->user()->cannot('viewSensitive', $environmentVariable)) {
            $input['value'] = $environmentVariable->value;
        }
        // The dialog shows null and an empty text in the same way, but only null lets Docker Compose use its default.
        // So a value that was and stays empty keeps its stored form.
        if ((string) ($input['value'] ?? null) === '' && (string) $environmentVariable->value === '') {
            $input['value'] = $environmentVariable->value;
        }

        return $this->saveVariable($environmentVariable, $input);
    }

    /**
     * Show::useComposeDefault(): an empty value, so the deployment uses the Compose default.
     */
    public function composeDefault(Request $request): JsonResponse
    {
        $environmentVariable = $this->variable($request);
        $this->authorize('update', $environmentVariable);

        $resource = $environmentVariable->resourceable;
        $composeInfo = $resource instanceof Application || $resource instanceof Service
            ? dockerComposeEnvironmentVariableInfo($resource->docker_compose_raw ?? $resource->docker_compose, $environmentVariable->key)
            : null;
        if ($environmentVariable->is_shown_once || $composeInfo === null || $composeInfo['default'] === null || $composeInfo['required']) {
            return SectionResponse::toasts([]);
        }

        $environmentVariable->preserve_compose_null = false;

        return $this->saveVariable($environmentVariable, [
            'key' => $environmentVariable->key,
            'value' => null,
            'comment' => $environmentVariable->comment,
            'is_multiline' => (bool) $environmentVariable->is_multiline,
            'is_literal' => (bool) $environmentVariable->is_literal,
            'is_runtime' => (bool) ($environmentVariable->is_runtime ?? true),
            'is_buildtime' => (bool) ($environmentVariable->is_buildtime ?? true),
        ]);
    }

    public function lock(Request $request): JsonResponse
    {
        $environmentVariable = $this->variable($request);
        $this->authorize('update', $environmentVariable);

        LockEnvironmentVariable::run($environmentVariable);

        return SectionResponse::toasts([]);
    }

    public function delete(Request $request): JsonResponse
    {
        $resource = self::resource($request);
        $environmentVariable = $this->variable($request, $resource);
        $this->authorize('delete', $environmentVariable);

        try {
            [$type, $message] = DeleteEnvironmentVariable::run($environmentVariable, $resource->type());
        } catch (\Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::toasts([[$type, $type === 'success' ? 'Success' : 'Error', $message]], ['deleted' => $type === 'success']);
    }

    /**
     * ShowHardcoded::copyValue(): the value that Docker Compose defines, resolved, for users who may update the resource.
     */
    public function hardcodedCopy(Request $request): JsonResponse
    {
        $resource = self::resource($request);
        $validated = $request->validate([
            'key' => ['required', 'string'],
            'service' => ['nullable', 'string'],
            'preview' => ['nullable', 'boolean'],
        ]);
        if ($request->user()->cannot('update', $resource)) {
            return response()->json(['value' => null]);
        }

        $isPreview = (bool) ($validated['preview'] ?? false);
        $variable = EnvironmentVariablesSection::table($resource, $request)
            ->findHardcoded($isPreview, $validated['key'], filled($validated['service'] ?? null) ? $validated['service'] : null);
        if ($variable === null) {
            return response()->json(['value' => null]);
        }

        $environmentVariable = EnvironmentVariable::make([
            'value' => $variable['value'],
            'is_preview' => $isPreview,
            'resourceable_type' => $resource->getMorphClass(),
            'resourceable_id' => $resource->id,
        ]);

        return response()->json(['value' => $environmentVariable->resolveReferencedValue()]);
    }

    /**
     * HasSecretManagerAutocomplete::fetchSecretManagerKeys(): the key names of the linked secret manager.
     */
    public function vaultKeys(Request $request): JsonResponse
    {
        $this->autocompleteResource = self::resource($request);

        try {
            return response()->json(['keys' => $this->fetchKeysOfResource()]);
        } catch (\RuntimeException $e) {
            return response()->json(['message' => $e->getMessage()], 429);
        }
    }

    protected function secretManagerResource(): ?Model
    {
        return $this->autocompleteResource;
    }

    /**
     * Livewire skipRender() of the trait: nothing to skip in a controller.
     */
    private function skipRender(): void {}

    /**
     * @param  array<string, mixed>  $input
     */
    private function saveVariable(EnvironmentVariable $environmentVariable, array $input): JsonResponse
    {
        try {
            $result = UpdateEnvironmentVariable::run($environmentVariable, $input);
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            return SectionResponse::toasts([['error', 'Error', e($e->getMessage())]], ['saved' => false]);
        }

        if (! $result['saved']) {
            return SectionResponse::toasts([['error', 'Error', $result['error']]], array_intersect_key($result, ['saved' => 1, 'key' => 1, 'value' => 1]));
        }

        return SectionResponse::toasts([['success', 'Success', 'Environment variable updated.']], ['saved' => true]);
    }

    /**
     * The resource of the route. The variables of a cluster preview come from its parent and are read-only.
     */
    private static function resource(Request $request): Model
    {
        $resource = ConfigurationResource::fromRequest($request)->resource;
        abort_if($resource instanceof NodeWorkload && $resource->isPreview(), 404);

        return $resource;
    }

    /**
     * The variable of the route, only among the variables of the resource of the route (production and preview).
     */
    private function variable(Request $request, ?Model $resource = null): EnvironmentVariable
    {
        $resource ??= self::resource($request);

        return EnvironmentVariable::query()
            ->where('resourceable_type', $resource->getMorphClass())
            ->where('resourceable_id', $resource->id)
            ->findOrFail((int) $request->route('environment_variable'));
    }
}
