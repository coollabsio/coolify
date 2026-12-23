<?php

namespace App\Actions\EnvironmentVariable;

use App\Models\EnvironmentVariable;
use App\Support\ValidationPatterns;
use Illuminate\Database\Eloquent\Model;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Adds one environment variable to an application, service, or standalone database (the "New Environment Variable"
 * dialog). Used by Livewire Project\Shared\EnvironmentVariable\All::submit($data) and the Svelte
 * EnvironmentVariablesSection. The caller validates the input with Add::rules() first.
 */
class AddEnvironmentVariable
{
    use AsAction;

    /**
     * @param  array{key: string, value: ?string, comment?: ?string, is_multiline?: bool, is_literal?: bool, is_runtime?: bool, is_buildtime?: bool, is_preview?: bool, copy_value_to_preview?: ?bool}  $data
     * @return array{0: 'success'|'error', 1: string} The toast that Livewire dispatches.
     */
    public function handle(Model $resource, array $data): array
    {
        $data['key'] = ValidationPatterns::validatedEnvironmentVariableKey($data['key']);
        $found = EnvironmentVariable::query()
            ->forResourceKey($resource->getMorphClass(), $resource->id, (bool) ($data['is_preview'] ?? false), $data['key'])
            ->exists();
        if ($found) {
            return ['error', 'Environment variable already exists.'];
        }

        $maxOrder = (($data['is_preview'] ?? false) ? $resource->environment_variables_preview() : $resource->environment_variables())->max('order') ?? 0;

        $environment = new EnvironmentVariable;
        $environment->key = $data['key'];
        $environment->value = $data['value'];
        $environment->is_multiline = $data['is_multiline'] ?? false;
        $environment->is_literal = $data['is_literal'] ?? false;
        $environment->is_runtime = $data['is_runtime'] ?? true;
        $environment->is_buildtime = $data['is_buildtime'] ?? true;
        $environment->is_preview = $data['is_preview'] ?? false;
        $environment->comment = $data['comment'] ?? null;
        $environment->copyValueToPreview = isset($data['copy_value_to_preview']) ? (bool) $data['copy_value_to_preview'] : null;
        $environment->resourceable_id = $resource->id;
        $environment->resourceable_type = $resource->getMorphClass();
        $environment->order = $maxOrder + 1;
        $environment->save();

        return ['success', 'Environment variable added.'];
    }
}
