<?php

namespace App\Actions\EnvironmentVariable;

use App\Models\EnvironmentVariable;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Bulk change of the build time or runtime availability of selected variables of one resource.
 * Used by Livewire Project\Shared\EnvironmentVariable\All::bulkUpdateAvailability() and the Svelte environment
 * variable endpoints. The caller authorizes `manageEnvironment` on the resource.
 */
class UpdateEnvironmentVariableAvailability
{
    use AsAction;

    public const FIELDS = ['is_buildtime', 'is_runtime'];

    /**
     * Ids of other resources, magic SERVICE_* variables, and Redis credentials stay unchanged.
     *
     * @param  array<int, mixed>  $ids
     * @return array{type: 'success'|'info'|'error', message: string, updatedIds: list<int>}
     *
     * @throws \InvalidArgumentException for a field other than build time or runtime.
     */
    public function handle(Model $resource, string $field, bool $value, array $ids): array
    {
        if (! in_array($field, self::FIELDS, true)) {
            throw new \InvalidArgumentException('Only build time and runtime availability can be changed in bulk.');
        }

        $ids = collect($ids)
            ->filter(fn (mixed $id): bool => is_int($id) || (is_string($id) && ctype_digit($id)))
            ->map(fn (int|string $id): int => (int) $id)
            ->unique()
            ->values();

        if ($ids->isEmpty()) {
            return ['type' => 'error', 'message' => 'Select at least one environment variable first.', 'updatedIds' => []];
        }

        $updatedIds = EnvironmentVariable::query()
            ->where('resourceable_type', $resource->getMorphClass())
            ->where('resourceable_id', $resource->id)
            ->whereIn('id', $ids->all())
            ->get()
            ->reject(fn (EnvironmentVariable $environmentVariable): bool => self::isLocked($resource, $environmentVariable))
            ->filter(fn (EnvironmentVariable $environmentVariable): bool => (bool) $environmentVariable->{$field} !== $value)
            ->each(function (EnvironmentVariable $environmentVariable) use ($field, $value): void {
                $environmentVariable->{$field} = $value;
                $environmentVariable->save();
            })
            ->map(fn (EnvironmentVariable $environmentVariable): int => (int) $environmentVariable->id)
            ->values()
            ->all();

        if ($updatedIds === []) {
            return ['type' => 'info', 'message' => 'The selected environment variables already have this availability.', 'updatedIds' => []];
        }

        $count = count($updatedIds);

        return [
            'type' => 'success',
            'message' => sprintf(
                '%s availability updated for %d %s.',
                $field === 'is_buildtime' ? 'Build time' : 'Runtime',
                $count,
                Str::plural('environment variable', $count),
            ),
            'updatedIds' => $updatedIds,
        ];
    }

    public static function isLocked(Model $resource, EnvironmentVariable $environmentVariable): bool
    {
        if (str($environmentVariable->key)->startsWith(['SERVICE_FQDN', 'SERVICE_URL', 'SERVICE_NAME'])) {
            return true;
        }

        return $resource->type() === 'standalone-redis'
            && in_array($environmentVariable->key, ['REDIS_PASSWORD', 'REDIS_USERNAME'], true);
    }
}
