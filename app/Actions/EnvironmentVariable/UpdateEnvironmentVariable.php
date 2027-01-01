<?php

namespace App\Actions\EnvironmentVariable;

use App\Events\ApplicationConfigurationChanged;
use App\Models\Application;
use App\Models\EnvironmentVariable;
use App\Models\NodeWorkload;
use App\Models\Service;
use App\Models\SharedEnvironmentVariable;
use App\Support\ValidationPatterns;
use Illuminate\Support\Facades\Validator;
use Illuminate\Validation\Rule;
use Illuminate\Validation\ValidationException;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the "Edit environment variable" dialog of one variable of a resource or one shared variable, with the checks
 * and the order of Livewire Project\Shared\EnvironmentVariable\Show::submit(): a Compose-linked name cannot change,
 * a name cannot take the key of another variable, a required variable cannot be empty, a locked value is never
 * read from the input (it is kept, or replaced by newLockedValue). The caller authorizes `update` on the variable.
 */
class UpdateEnvironmentVariable
{
    use AsAction;

    /**
     * @param  array{key: string, value?: ?string, comment?: ?string, is_multiline: bool, is_literal: bool, is_runtime?: bool, is_buildtime?: bool, newLockedValue?: ?string, allContainers?: bool, compose_services?: list<string>, is_file_secret?: bool, secret_file_uid?: ?string, secret_file_gid?: ?string, secret_file_mode?: ?string}  $input
     *                                                                                                                                                                                                                                                                                                                                                 `allContainers` / `compose_services`: the Containers of a variable of a Docker Compose resource (Show::$allContainers); left out, the scope stays.
     *                                                                                                                                                                                                                                                                                                                                                 `is_file_secret` / `secret_file_*`: the Delivery of a variable of a cluster application (Show::$is_file_secret); left out, it stays.
     * @return array{saved: bool, error?: string, key?: string, value?: ?string}
     *                                                                           `key` / `value`: the field values to show again after an error (Livewire resets them).
     *
     * @throws ValidationException with Show::rules() and Show::messages().
     */
    public function handle(EnvironmentVariable|SharedEnvironmentVariable $environmentVariable, array $input): array
    {
        $isSharedVariable = $environmentVariable instanceof SharedEnvironmentVariable;
        $key = (string) ($input['key'] ?? '');
        $isRequired = (bool) $environmentVariable->is_required;

        $composeInfo = $isSharedVariable ? null : $this->composeInfo($environmentVariable);
        if ($composeInfo !== null) {
            $storedKey = $environmentVariable->fresh()?->key;
            if ($storedKey === null || $key !== $storedKey) {
                return ['saved' => false, 'error' => 'Compose-linked environment variable names cannot be changed.', 'key' => $storedKey ?? $key];
            }
        }

        if (! $isSharedVariable && $environmentVariable->sameKeyVariables(ValidationPatterns::normalizeEnvironmentVariableKey($key))->exists()) {
            return ['saved' => false, 'error' => 'Environment variable already exists.', 'key' => $environmentVariable->key];
        }

        $newLockedValue = $input['newLockedValue'] ?? null;
        $submittedValue = $environmentVariable->is_shown_once
            ? (filled($newLockedValue) ? $newLockedValue : $environmentVariable->value)
            : ($input['value'] ?? null);
        if (! $isSharedVariable && $isRequired && str($submittedValue)->isEmpty()) {
            return [
                'saved' => false,
                'error' => 'Required environment variables cannot be empty.',
                ...($environmentVariable->is_shown_once ? [] : ['value' => $environmentVariable->getOriginal('value')]),
            ];
        }

        $data = [
            ...$input,
            'key' => ValidationPatterns::normalizeEnvironmentVariableKey($key),
            'is_shown_once' => (bool) $environmentVariable->is_shown_once,
            'is_required' => $isRequired,
        ];
        $rules = [
            'key' => ValidationPatterns::environmentVariableKeyRules(),
            'value' => 'nullable',
            'comment' => 'nullable|string|max:256',
            'is_multiline' => 'required|boolean',
            'is_literal' => 'required|boolean',
            'is_shown_once' => 'required|boolean',
            'newLockedValue' => 'nullable|string',
        ];
        if (! $isSharedVariable) {
            $rules += [
                'is_runtime' => 'required|boolean',
                'is_buildtime' => 'required|boolean',
                'is_required' => 'required|boolean',
            ];
        }
        $messages = ValidationPatterns::environmentVariableKeyMessages('key');
        $composeServiceNames = ! $isSharedVariable && array_key_exists('allContainers', $input)
            ? composeServiceNamesForEnvironmentScope($environmentVariable->resourceable)
            : [];
        if ($composeServiceNames !== []) {
            $staleServices = array_values(array_diff($environmentVariable->compose_services ?? [], $composeServiceNames));
            $rules += [
                'allContainers' => 'boolean',
                'compose_services' => ['array', 'required_if:allContainers,false'],
                'compose_services.*' => ['string', Rule::in([...$composeServiceNames, ...$staleServices])],
            ];
            $messages += [
                'compose_services.*.in' => 'The container ":input" is not in the Compose file.',
                'compose_services.required_if' => 'Select at least one container, or select All containers.',
            ];
        }
        // Only cluster applications can deliver a variable as a file.
        $hasFileSecret = ! $isSharedVariable && array_key_exists('is_file_secret', $input)
            && $environmentVariable->resourceable_type === NodeWorkload::class;
        if ($hasFileSecret) {
            $rules += [
                'is_file_secret' => 'required|boolean',
                'secret_file_uid' => 'nullable|integer|between:0,2147483647',
                'secret_file_gid' => 'nullable|integer|between:0,2147483647',
                'secret_file_mode' => ['nullable', 'regex:/^0?[0-7]{3}$/'],
            ];
            $messages += [
                'secret_file_uid.*' => 'The owner UID must be a number from 0 to 2147483647.',
                'secret_file_gid.*' => 'The group GID must be a number from 0 to 2147483647.',
                'secret_file_mode.regex' => 'The mode must be 3 or 4 octal digits, for example 0400.',
            ];
        }
        $validated = Validator::make($data, $rules, $messages)->validate();

        if (! $isSharedVariable) {
            $environmentVariable->is_required = $isRequired;
            $environmentVariable->is_runtime = (bool) $validated['is_runtime'];
            $environmentVariable->is_buildtime = (bool) $validated['is_buildtime'];
            if ($composeServiceNames !== []) {
                $environmentVariable->compose_services = $validated['allContainers'] ? null : array_values($validated['compose_services'] ?? []);
            }
        }
        if ($hasFileSecret) {
            $environmentVariable->is_file_secret = (bool) $validated['is_file_secret'];
            $environmentVariable->secret_file_uid = filled($validated['secret_file_uid'] ?? null) ? (int) $validated['secret_file_uid'] : null;
            $environmentVariable->secret_file_gid = filled($validated['secret_file_gid'] ?? null) ? (int) $validated['secret_file_gid'] : null;
            $environmentVariable->secret_file_mode = filled($validated['secret_file_mode'] ?? null) ? $validated['secret_file_mode'] : null;
        }
        data_forget($environmentVariable, 'real_value');
        $environmentVariable->key = $validated['key'];
        // The form never holds a locked value, so keep the stored one and keep the lock.
        if (! $environmentVariable->is_shown_once) {
            $environmentVariable->value = $validated['value'] ?? null;
        } elseif (filled($newLockedValue)) {
            $environmentVariable->value = $newLockedValue;
        }
        $environmentVariable->comment = $validated['comment'] ?? null;
        $environmentVariable->is_multiline = (bool) $validated['is_multiline'];
        $environmentVariable->is_literal = (bool) $validated['is_literal'];
        $environmentVariable->save();

        $resource = $isSharedVariable ? null : $environmentVariable->resourceable;
        if ($isRequired && $resource instanceof Service) {
            event(new ApplicationConfigurationChanged($resource->team()->id));
        }

        return ['saved' => true];
    }

    /**
     * Show::serverComposeInfo(): the Compose info of the stored variable.
     *
     * @return array{services: list<string>, default: ?string, operator: ?string, required: bool}|null
     */
    private function composeInfo(EnvironmentVariable $environmentVariable): ?array
    {
        $stored = $environmentVariable->fresh();
        if ($stored === null) {
            return null;
        }

        $resource = $stored->resourceable;
        if (! $resource instanceof Application && ! $resource instanceof Service) {
            return null;
        }

        return dockerComposeEnvironmentVariableInfo($resource->docker_compose_raw ?? $resource->docker_compose, $stored->key);
    }
}
