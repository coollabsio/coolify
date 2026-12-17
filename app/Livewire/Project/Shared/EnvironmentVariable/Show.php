<?php

namespace App\Livewire\Project\Shared\EnvironmentVariable;

use App\Events\ApplicationConfigurationChanged;
use App\Models\Application;
use App\Models\EnvironmentVariable as ModelsEnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Services\SharedVariableCanvas;
use App\Support\ValidationPatterns;
use App\Traits\EnvironmentVariableAnalyzer;
use App\Traits\EnvironmentVariableProtection;
use App\Traits\HasSecretManagerAutocomplete;
use App\Traits\HasSharedVariableAutocomplete;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Livewire\Attributes\Computed;
use Livewire\Attributes\Locked;
use Livewire\Attributes\Reactive;
use Livewire\Component;

class Show extends Component
{
    public bool $showEnvironmentType = true;

    public bool $selectable = false;

    /** @var array{services: list<string>, default: ?string, operator: ?string, required: bool}|null */
    public ?array $composeInfo = null;

    /**
     * A preview variable that still has the production value. The parent list compares the values.
     * Null when the parent does not compare (for example shared variables).
     */
    #[Reactive]
    public ?bool $sameAsProduction = null;

    use AuthorizesRequests, EnvironmentVariableAnalyzer, EnvironmentVariableProtection, HasSecretManagerAutocomplete, HasSharedVariableAutocomplete;

    protected function secretManagerResource(): ?Model
    {
        return $this->isSharedVariable ? null : $this->env->resourceable;
    }

    protected function sharedVariableResource(): ?Model
    {
        return $this->secretManagerResource();
    }

    public ModelsEnvironmentVariable|SharedEnvironmentVariable $env;

    public bool $isDisabled = false;

    public bool $isLocked = false;

    public bool $isMagicVariable = false;

    public bool $isSharedVariable = false;

    public string $type;

    public int $tableAlphabeticalOrder = 0;

    public int $tableCreationOrder = 0;

    public string $key;

    public ?string $value = null;

    public ?string $real_value = null;

    public ?string $comment = null;

    public bool $is_shared = false;

    public bool $is_multiline = false;

    public bool $is_literal = false;

    public bool $is_shown_once = false;

    public bool $is_runtime = true;

    public bool $is_buildtime = true;

    /** A cluster application reads the value from /run/secrets/<key> instead of its environment. */
    public bool $is_file_secret = false;

    /** The owner and the mode of the secret file (decision 0008 amendment). Empty keeps root and 0444. */
    public ?string $secret_file_uid = null;

    public ?string $secret_file_gid = null;

    public ?string $secret_file_mode = null;

    public bool $is_required = false;

    public bool $is_really_required = false;

    /**
     * How coolify.json sets this variable: value, required, generate, or ref.
     */
    #[Locked]
    public ?string $configForm = null;

    #[Locked]
    public bool $configValueMissing = false;

    public bool $is_redis_credential = false;

    /** All Compose services get the variable, also ones that the Compose file gets later. */
    public bool $allContainers = true;

    /** @var list<string> The Compose services that get the variable when is off. */
    public array $compose_services = [];

    public bool $isValueHidden = false;

    /**
     * Decrypted value / real_value are only needed in the edit modal (or after save).
     * Keeping them unloaded for table rows avoids decrypting every visible env on each page change.
     */
    public bool $valuesLoaded = false;

    /**
     * Entangled with the edit modal open state so the modal stays open across the
     * async loadValues() re-render (open immediately, decrypt after).
     */
    public bool $editorOpen = false;

    /**
     * A new value for a locked variable. The locked value is never sent to the browser, but it can be replaced.
     */
    public ?string $newLockedValue = null;

    public array $problematicVariables = [];

    /**
     * The variable was saved before exact escaping, and the container gets a different value.
     */
    public bool $legacyEscapingChangesValue = false;

    protected $listeners = [
        'refresh',
        'compose_loaded' => '$refresh',
    ];

    protected function rules(): array
    {
        return [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'nullable',
            'comment' => 'nullable|string|max:256',
            'is_multiline' => 'required|boolean',
            'is_literal' => 'required|boolean',
            'is_shown_once' => 'required|boolean',
            'is_runtime' => 'required|boolean',
            'is_buildtime' => 'required|boolean',
            'is_file_secret' => 'required|boolean',
            'secret_file_uid' => 'nullable|integer|between:0,2147483647',
            'secret_file_gid' => 'nullable|integer|between:0,2147483647',
            'secret_file_mode' => ['nullable', 'regex:/^0?[0-7]{3}$/'],
            'real_value' => 'nullable',
            'newLockedValue' => 'nullable|string',
            'is_required' => 'required|boolean',
            ...($this->composeServiceNames === [] ? [] : [
                'allContainers' => 'boolean',
                'compose_services' => ['array', 'required_if:allContainers,false'],
                'compose_services.*' => ['string', Rule::in($this->composeServiceOptionNames())],
            ]),
        ];
    }

    protected function messages(): array
    {
        return [
            ...ValidationPatterns::environmentVariableKeyMessages('key'),
            'secret_file_uid.*' => 'The owner UID must be a number from 0 to 2147483647.',
            'secret_file_gid.*' => 'The group GID must be a number from 0 to 2147483647.',
            'secret_file_mode.regex' => 'The mode must be 3 or 4 octal digits, for example 0400.',
            'compose_services.*.in' => 'The container ":input" is not in the Compose file.',
            'compose_services.required_if' => 'Select at least one container, or select All containers.',
        ];
    }

    /**
     * The Compose services that the variable can be limited to. Empty hides the container picker.
     *
     * @return list<string>
     */
    #[Computed]
    public function composeServiceNames(): array
    {
        return $this->env instanceof ModelsEnvironmentVariable ? composeServiceNamesForEnvironmentScope($this->resource) : [];
    }

    /**
     * Saved services that are no longer in the Compose file. They stay until the user removes them.
     *
     * @return list<string>
     */
    #[Computed]
    public function staleComposeServices(): array
    {
        if ($this->composeServiceNames === []) {
            return [];
        }

        return array_values(array_diff($this->env->compose_services ?? [], $this->composeServiceNames));
    }

    /** @return list<string> */
    private function composeServiceOptionNames(): array
    {
        return [...$this->composeServiceNames, ...$this->staleComposeServices];
    }

    public function mount()
    {
        if ($this->composeInfo !== null && ! (auth()->user()?->can('update', $this->resource) ?? false)) {
            $this->composeInfo['default'] = null;
        }
        $this->syncData();
        if ($this->env->getMorphClass() === SharedEnvironmentVariable::class) {
            $this->isSharedVariable = true;
        }
        $this->checkEnvs();
        if ($this->type === 'standalone-redis' && ($this->env->key === 'REDIS_PASSWORD' || $this->env->key === 'REDIS_USERNAME')) {
            $this->is_redis_credential = true;
        }
        $this->problematicVariables = self::getProblematicVariablesForFrontend();
    }

    #[Computed]
    public function resource()
    {
        return $this->env->resourceable ?? $this->env;
    }

    public function refresh()
    {
        if (! $this->env->exists || ! $this->env->fresh()) {
            return;
        }
        $this->valuesLoaded = false;
        $this->syncData();
        $this->checkEnvs();
    }

    /**
     * Decrypt and resolve values only when the edit modal is opened.
     */
    public function loadValues(): void
    {
        $this->authorize('view', $this->env);

        // Users without viewSensitive open the editor with the value hidden; nothing to decrypt.
        if ($this->valuesLoaded || $this->valuesHiddenForUser()) {
            return;
        }

        // List queries omit the encrypted value column; refresh so edit has a full model.
        if ($this->env->exists) {
            $fresh = $this->env->fresh();
            if ($fresh) {
                $fresh->setAppends([]);
                $this->env = $fresh;
            }
        }

        $this->hydrateValueFields();
        $this->legacyEscapingChangesValue = $this->env instanceof ModelsEnvironmentVariable
            && is_object($this->env->resourceable)
            && method_exists($this->env->resourceable, 'legacyEscapingChangesValue')
            && $this->env->resourceable->legacyEscapingChangesValue($this->env);
        $this->valuesLoaded = true;
    }

    public function copyValue(): ?string
    {
        if ($this->env->is_shown_once || $this->valuesHiddenForUser()) {
            return null;
        }

        if (! $this->env instanceof ModelsEnvironmentVariable) {
            return $this->env->value;
        }

        return $this->env->get_real_environment_variables_with_server(
            $this->env->resolveReferencedValue(),
            $this->env->resourceable,
            revealLockedSharedVariables: false,
            canReveal: ModelsEnvironmentVariable::sharedVariablesReadableBy(auth()->user()),
        );
    }

    private function keyBelongsToAnotherVariable(): bool
    {
        if ($this->isSharedVariable) {
            return false;
        }

        return $this->env->sameKeyVariables(ValidationPatterns::normalizeEnvironmentVariableKey($this->key))->exists();
    }

    private function syncData(bool $toModel = false): void
    {
        if ($toModel) {
            $this->key = ValidationPatterns::normalizeEnvironmentVariableKey($this->key);

            if ($this->isSharedVariable) {
                $this->validate([
                    'key' => ValidationPatterns::environmentVariableKeyRules(),
                    'value' => 'nullable',
                    'comment' => 'nullable|string|max:256',
                    'is_multiline' => 'required|boolean',
                    'is_literal' => 'required|boolean',
                    'is_shown_once' => 'required|boolean',
                    'real_value' => 'nullable',
                    'newLockedValue' => 'nullable|string',
                ]);
            } else {
                $this->validate();
                $this->env->is_required = $this->is_required;
                $this->env->is_runtime = $this->is_runtime;
                $this->env->is_buildtime = $this->is_buildtime;
                $this->env->is_shared = $this->is_shared;
                // Only cluster applications can deliver a variable as a file.
                if ($this->env->resourceable_type === NodeWorkload::class) {
                    $this->env->is_file_secret = $this->is_file_secret;
                    $this->env->secret_file_uid = filled($this->secret_file_uid) ? (int) $this->secret_file_uid : null;
                    $this->env->secret_file_gid = filled($this->secret_file_gid) ? (int) $this->secret_file_gid : null;
                    $this->env->secret_file_mode = filled($this->secret_file_mode) ? $this->secret_file_mode : null;
                }
                if ($this->composeServiceNames !== []) {
                    $this->env->compose_services = $this->allContainers ? null : $this->compose_services;
                }
            }
            $this->env->key = $this->key;
            // The form never holds a locked value, so keep the stored one and keep the lock.
            if (! $this->env->is_shown_once) {
                $this->env->value = $this->value;
                $this->env->is_shown_once = $this->is_shown_once;
            } elseif (filled($this->newLockedValue)) {
                $this->env->value = $this->newLockedValue;
            }
            $this->env->comment = $this->comment;
            $this->env->is_multiline = $this->is_multiline;
            $this->env->is_literal = $this->is_literal;
            $this->env->save();
            $this->newLockedValue = null;
            unset($this->staleComposeServices);
            $this->valuesLoaded = true;
        } else {
            // Table metadata only — never decrypt here. Values load via loadValues().
            $this->env->setAppends([]);
            $this->key = $this->env->key;
            $this->comment = $this->env->comment;
            $this->is_multiline = (bool) $this->env->is_multiline;
            $this->is_literal = (bool) $this->env->is_literal;
            $this->is_shown_once = (bool) $this->env->is_shown_once;
            $this->is_runtime = (bool) ($this->env->is_runtime ?? true);
            $this->is_buildtime = (bool) ($this->env->is_buildtime ?? true);
            $this->is_required = (bool) ($this->env->is_required ?? false);
            $this->is_file_secret = (bool) ($this->env->getAttributes()['is_file_secret'] ?? false);
            $this->secret_file_uid = $this->env->secret_file_uid === null ? null : (string) $this->env->secret_file_uid;
            $this->secret_file_gid = $this->env->secret_file_gid === null ? null : (string) $this->env->secret_file_gid;
            $this->secret_file_mode = $this->env->secret_file_mode;
            $this->compose_services = $this->env instanceof ModelsEnvironmentVariable ? ($this->env->compose_services ?? []) : [];
            $this->allContainers = $this->compose_services === [];
            // Use the stored column, not the value-based accessor (that decrypts).
            $this->is_shared = (bool) ($this->env->getAttributes()['is_shared'] ?? false);
            $this->isValueHidden = $this->valuesHiddenForUser();
            $this->syncConfigForm();

            if ($this->valuesLoaded) {
                $this->hydrateValueFields();
            } else {
                $this->value = null;
                $this->real_value = null;
                $this->is_really_required = $this->requiredValueIsMissing();
            }
        }
    }

    private function syncConfigForm(): void
    {
        $this->configForm = $this->env instanceof ModelsEnvironmentVariable ? ($this->env->config_meta['form'] ?? null) : null;
        // Decrypts only file-required values, and only to know if one is set.
        $this->configValueMissing = $this->configForm === 'required'
            && blank($this->valuesLoaded ? $this->env->value : ModelsEnvironmentVariable::query()->whereKey($this->env->getKey())->first(['id', 'value'])?->value);
    }

    /**
     * The table row omits the encrypted value, so read it again for required variables only.
     */
    private function requiredValueIsMissing(): bool
    {
        if (! $this->is_required) {
            return false;
        }

        if (! $this->env instanceof ModelsEnvironmentVariable || ! $this->env->exists) {
            return true;
        }

        return $this->env->fresh()?->is_really_required ?? true;
    }

    private function hydrateValueFields(): void
    {
        $this->value = $this->env->value;
        $this->is_shared = (bool) ($this->env->is_shared ?? false);

        if ($this->is_shared) {
            $this->real_value = $this->env instanceof ModelsEnvironmentVariable
                ? $this->env->displayRealValue()
                : $this->env->real_value;
            $this->is_really_required = $this->is_required && blank($this->real_value);
        } else {
            $this->real_value = null;
            $this->is_really_required = $this->is_required && blank($this->value);
        }

        if ($this->env->is_shown_once || $this->valuesHiddenForUser()) {
            $this->value = null;
            $this->real_value = null;
        }

        $this->isValueHidden = $this->valuesHiddenForUser();
    }

    private function valuesHiddenForUser(): bool
    {
        return auth()->user()?->cannot('viewSensitive', $this->env) ?? true;
    }

    public function checkEnvs()
    {
        $this->isDisabled = false;
        $this->isMagicVariable = false;

        if (str($this->env->key)->startsWith('SERVICE_FQDN') || str($this->env->key)->startsWith('SERVICE_URL') || str($this->env->key)->startsWith('SERVICE_NAME')) {
            $this->isDisabled = true;
            $this->isMagicVariable = true;
        }

        if ($this->env->is_shown_once) {
            $this->isLocked = true;
        }
    }

    public function serialize()
    {
        data_forget($this->env, 'real_value');
    }

    public function lock()
    {
        $this->authorize('update', $this->env);

        $this->env->is_shown_once = true;
        if ($this->isSharedVariable) {
            unset($this->env->is_required);
        }
        $this->serialize();
        $this->env->save();
        $this->refresh();
        $this->dispatch('refreshEnvs')->to(All::class);
    }

    public function instantSave()
    {
        $this->submit();
    }

    public function useComposeDefault(): void
    {
        $this->authorize('update', $this->env);
        $this->loadValues();
        $composeInfo = $this->serverComposeInfo();
        if ($this->env->is_shown_once || $composeInfo === null || $composeInfo['default'] === null || $composeInfo['required']) {
            return;
        }

        $this->env->preserve_compose_null = false;
        $this->value = null;
        $this->submit();
    }

    public function submit()
    {
        try {
            $this->authorize('update', $this->env);
            $this->loadValues();

            $composeInfo = $this->serverComposeInfo();
            if ($composeInfo !== null) {
                $storedKey = $this->env->fresh()?->key;
                if ($storedKey === null || $this->key !== $storedKey) {
                    $this->key = $storedKey ?? $this->key;
                    $this->dispatch('error', 'Compose-linked environment variable names cannot be changed.');

                    return;
                }
            }

            if ($this->keyBelongsToAnotherVariable()) {
                $this->key = $this->env->key;
                $this->dispatch('error', 'Environment variable already exists.');

                return;
            }

            $submittedValue = $this->env->is_shown_once
                ? (filled($this->newLockedValue) ? $this->newLockedValue : $this->env->value)
                : $this->value;
            if (! $this->isSharedVariable && $this->is_required && str($submittedValue)->isEmpty()) {
                if (! $this->env->is_shown_once) {
                    $this->value = $this->env->getOriginal('value');
                }
                $this->dispatch('error', 'Required environment variables cannot be empty.');

                return;
            }

            $this->serialize();
            $this->syncData(true);
            $this->syncData(false);
            $this->dispatch('success', 'Environment variable updated.');
            $this->dispatch('environment-variable-updated', envId: $this->env->id);
            $this->dispatch('envsUpdated');
            $this->dispatch('configurationChanged');
            if ($this->env instanceof ModelsEnvironmentVariable && $this->env->resourceable_type === Application::class) {
                // The value change can add or remove "Same as production" badges on other rows.
                $this->dispatch('refreshEnvs')->to(All::class);
            }

            if ($this->is_required && $this->resource instanceof Service) {
                event(new ApplicationConfigurationChanged($this->resource->team()->id));
            }
        } catch (ValidationException $e) {
            throw $e;
        } catch (\Exception $e) {
            return handleError($e);
        }
    }

    /** @return array{services: list<string>, default: ?string, operator: ?string, required: bool}|null */
    private function serverComposeInfo(): ?array
    {
        if ($this->isSharedVariable) {
            return null;
        }

        $storedEnvironmentVariable = $this->env->fresh();
        if ($storedEnvironmentVariable === null) {
            return null;
        }

        $resource = $storedEnvironmentVariable->resourceable;
        if (! $resource instanceof Application && ! $resource instanceof Service) {
            return null;
        }

        return dockerComposeEnvironmentVariableInfo(
            $resource->docker_compose_raw ?? $resource->docker_compose,
            $storedEnvironmentVariable->key
        );
    }

    /**
     * Shared variables only: the connect envs canvas with this variable selected.
     */
    #[Computed]
    public function connectLink(): ?string
    {
        return $this->isSharedVariable ? app(SharedVariableCanvas::class)->connectLink($this->env) : null;
    }

    public function delete()
    {
        try {
            $this->authorize('delete', $this->env);

            // A Compose variable must keep one row, but an extra copy of it can go.
            $isDuplicate = ! $this->isSharedVariable && $this->env->sameKeyVariables()->exists();
            if (! $isDuplicate && ($this->type === 'service' || $this->type === 'application' && $this->env->resourceable?->docker_compose)) {
                [$isUsed, $reason] = $this->isEnvironmentVariableUsedInDockerCompose($this->env->key, $this->env->resourceable?->docker_compose);

                if ($isUsed) {
                    $this->dispatch('error', "Cannot delete environment variable '{$this->env->key}' <br><br>Please remove it from the Docker Compose file first.");

                    return;
                }
            }

            $this->env->delete();
            $this->dispatch('environmentVariableDeleted');
            $this->dispatch('success', 'Environment variable deleted successfully.');
        } catch (\Exception $e) {
            return handleError($e);
        }
    }
}
