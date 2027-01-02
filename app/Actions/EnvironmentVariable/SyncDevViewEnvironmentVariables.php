<?php

namespace App\Actions\EnvironmentVariable;

use App\Models\EnvironmentVariable;
use App\Models\Service;
use App\Support\ValidationPatterns;
use App\Traits\EnvironmentVariableProtection;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the developer view (bulk .env editor) of the environment variables of an application, service, or standalone
 * database: deletes the variables that are not in the text (except Coolify's generated Compose variables and
 * variables that Docker Compose uses), updates and creates the others, and sets their order.
 * Used by Livewire Project\Shared\EnvironmentVariable\All::submit() and the Svelte EnvironmentVariablesSection.
 */
class SyncDevViewEnvironmentVariables
{
    use AsAction, EnvironmentVariableProtection;

    private const GENERATED_PREFIXES = ['SERVICE_FQDN', 'SERVICE_URL', 'SERVICE_NAME'];

    /**
     * Parses the text of one textarea (parseEnvDevView) and normalizes the keys. With the resource, a "containers="
     * flag may name the services of its Compose file. Throws \InvalidArgumentException for an invalid "# coolify:"
     * line, a duplicate key, an empty required value, or an unknown container, so that nothing is saved.
     *
     * @return array<string, array{value: string, comment: ?string, settings: array<string, bool>}>
     */
    public static function parse(?string $text, ?Model $resource = null, bool $isPreview = false): array
    {
        $composeServiceNames = $resource === null ? [] : composeServiceNamesForEnvironmentScope($resource);
        $variables = self::normalize(parseEnvDevView($text, EnvironmentVariable::DEV_VIEW_FLAG_DEFAULTS, $composeServiceNames !== []));
        if ($resource !== null) {
            $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';
            $required = $resource->$method()->where('is_required', true)
                ->where('is_shown_once', false)
                ->where('is_multiline', false)
                ->pluck('key')->flip();
            foreach ($variables as $key => $data) {
                if ($required->has($key) && ! str($key)->startsWith(self::GENERATED_PREFIXES) && trim($data['value'] ?? '', "\r\n") === '') {
                    throw new \InvalidArgumentException("{$key}: Required environment variables cannot be empty.");
                }
            }
        }

        if ($resource !== null && $composeServiceNames !== []) {
            self::ensureKnownComposeServices($resource, $variables, $isPreview, $composeServiceNames);
        }

        return $variables;
    }

    /**
     * A "containers=" flag may name the services of the Compose file, and the names that the variable
     * already has, so that a service removed from the Compose file does not block the save.
     *
     * @param  array<string, array{settings: array<string, mixed>}>  $variables
     * @param  list<string>  $composeServiceNames
     */
    private static function ensureKnownComposeServices(Model $resource, array $variables, bool $isPreview, array $composeServiceNames): void
    {
        $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';
        $storedScopes = $resource->$method()->whereNotNull('compose_services')->pluck('compose_services', 'key');

        foreach ($variables as $key => $data) {
            $unknown = array_diff($data['settings']['compose_services'] ?? [], $composeServiceNames, $storedScopes[$key] ?? []);
            if ($unknown !== []) {
                throw new \InvalidArgumentException("{$key}: unknown container \"".implode('", "', $unknown).'". Containers in the Compose file: '.implode(', ', $composeServiceNames).'.');
            }
        }
    }

    /**
     * @param  array<string|int, mixed>  $variables
     * @return array<string, mixed>
     */
    public static function normalize(array $variables): array
    {
        $normalizedVariables = [];

        foreach ($variables as $key => $data) {
            $normalizedKey = ValidationPatterns::validatedEnvironmentVariableKey((string) $key);

            if (array_key_exists($normalizedKey, $normalizedVariables)) {
                throw new \InvalidArgumentException("Duplicate environment variable key after normalization: {$normalizedKey}.");
            }

            $normalizedVariables[$normalizedKey] = $data;
        }

        return $normalizedVariables;
    }

    /**
     * Livewire All::handleBulkSubmit(). Returns the toasts in the order that Livewire dispatches them.
     *
     * @param  array<string, mixed>  $variables  parse() of the production text
     * @param  array<string, mixed>  $previewVariables  parse() of the preview text
     * @return list<array{0: 'success'|'error', 1: string}>
     */
    public function handle(Model $resource, array $variables, array $previewVariables, bool $withPreview): array
    {
        $messages = [];
        $changesMade = false;
        $errorOccurred = false;

        $deletedCount = $this->deleteRemovedVariables($resource, false, $variables, $messages);
        if ($deletedCount > 0) {
            $changesMade = true;
        } elseif ($deletedCount < 0) {
            $errorOccurred = true;
        }

        if ($this->updateOrCreateVariables($resource, false, $variables) > 0) {
            $changesMade = true;
        }

        if ($withPreview) {
            $deletedPreviewCount = $this->deleteRemovedVariables($resource, true, $previewVariables, $messages);
            if ($deletedPreviewCount > 0) {
                $changesMade = true;
            } elseif ($deletedPreviewCount < 0) {
                $errorOccurred = true;
            }

            if ($this->updateOrCreateVariables($resource, true, $previewVariables) > 0) {
                $changesMade = true;
            }
        }

        if ($changesMade && ! $errorOccurred) {
            $messages[] = ['success', 'Environment variables updated.'];
        }

        return $messages;
    }

    /**
     * Livewire All::updateOrder(): the order of the keys in the developer view texts.
     */
    public static function updateOrder(Model $resource, ?string $variables, ?string $previewVariables, bool $withPreview): void
    {
        $order = 1;
        foreach (self::normalize(parseEnvFormatToArray($variables)) as $key => $value) {
            $env = $resource->environment_variables()->where('key', $key)->first();
            if ($env) {
                $env->order = $order;
                $env->save();
            }
            $order++;
        }

        if ($withPreview) {
            $order = 1;
            foreach (self::normalize(parseEnvFormatToArray($previewVariables)) as $key => $value) {
                $env = $resource->environment_variables_preview()->where('key', $key)->first();
                if ($env) {
                    $env->order = $order;
                    $env->save();
                }
                $order++;
            }
        }
    }

    /**
     * @param  list<array{0: 'success'|'error', 1: string}>  $messages
     */
    private function deleteRemovedVariables(Model $resource, bool $isPreview, array $variables, array &$messages): int
    {
        $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';

        $variablesToDelete = $resource->$method()->whereNotIn('key', array_keys($variables))->get();

        // Generated Compose variables are managed by Coolify and must survive a bulk
        // replacement even when they are omitted from the pasted environment file.
        $variablesToDelete = $variablesToDelete->reject(
            fn (EnvironmentVariable $environmentVariable): bool => $this->isProtectedEnvironmentVariable($environmentVariable->key)
                // Endpoint URLs are edited on the Domains page, which overwrites these variables.
                || ($resource instanceof Service && in_array($environmentVariable->key, $resource->endpointVariableKeys(), true))
        );

        if ($variablesToDelete->isEmpty()) {
            return 0;
        }

        if ($resource->type() === 'service' || $resource->build_pack === 'dockercompose') {
            foreach ($variablesToDelete as $envVar) {
                [$isUsed] = $this->isEnvironmentVariableUsedInDockerCompose($envVar->key, $resource->docker_compose);

                if ($isUsed) {
                    $messages[] = ['error', "Cannot delete environment variable '{$envVar->key}' <br><br>Please remove it from the Docker Compose file first."];

                    return -1;
                }
            }
        }

        // Delete each model, so the audit log records each deletion.
        $variablesToDelete->each->delete();

        return $variablesToDelete->count();
    }

    private function updateOrCreateVariables(Model $resource, bool $isPreview, array $variables): int
    {
        $count = 0;
        foreach ($variables as $key => $data) {
            if (str($key)->startsWith(self::GENERATED_PREFIXES)) {
                continue;
            }

            $value = is_array($data) ? ($data['value'] ?? '') : $data;
            $comment = is_array($data) ? ($data['comment'] ?? null) : null;

            $method = $isPreview ? 'environment_variables_preview' : 'environment_variables';
            // A key can have copies from earlier duplicate saves. Each copy gets the saved value,
            // so that a deployment uses this value whichever copy it reads last.
            $copies = $resource->$method()->where('key', $key)->get();

            foreach ($copies as $found) {
                if (! $found->is_shown_once && ! $found->is_multiline && formatEnvValueForDevView($found->value) !== null) {
                    $changed = false;

                    // Null and an empty text both show as `KEY=`, but only null lets Docker Compose use its default.
                    // So a value that was and stays empty keeps its stored form.
                    if ((string) $found->value !== (string) $value) {
                        $found->value = $value;
                        $changed = true;
                    }

                    // Only update comment from inline comment if one is provided (overwrites existing)
                    if ($comment !== null && $found->comment !== $comment) {
                        $found->comment = $comment;
                        $changed = true;
                    }

                    // Flags change only when a "# coolify:" line sets them
                    $found->fill($data['settings']);

                    if ($changed || $found->isDirty()) {
                        $found->save();
                        $count++;
                    }
                }
            }

            if ($copies->isEmpty()) {
                $environment = new EnvironmentVariable;
                $environment->key = $key;
                $environment->value = $value;
                $environment->comment = $comment;
                $environment->is_multiline = false;
                $environment->fill($data['settings']);
                $environment->is_preview = $isPreview;
                $environment->resourceable_id = $resource->id;
                $environment->resourceable_type = $resource->getMorphClass();

                $environment->save();
                $count++;
            }
        }

        return $count;
    }
}
