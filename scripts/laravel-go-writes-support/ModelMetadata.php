<?php

namespace Scripts\LaravelGoWrites;

use App\Models\BaseModel;
use App\Traits\Auditable;
use App\Traits\ClearsGlobalSearchCache;
use App\Traits\HasSafeStringAttribute;
use App\Traits\ScopedByAccessGrants;
use Closure;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\SoftDeletes;
use Illuminate\Support\Facades\Event;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;
use ReflectionClass;
use ReflectionFunction;
use ReflectionMethod;

/**
 * Describes the Eloquent models for backend/internal/apiwrite/models.json: casts, audit rules, mutators, and model events.
 * It reads the code of the models, so it is a generator and not a test. scripts/test-laravel-go-writes --update-metadata runs it.
 */
final class ModelMetadata
{
    private const EVENTS = ['creating', 'created', 'updating', 'updated', 'saving', 'saved', 'deleting', 'deleted', 'retrieved', 'forceDeleting'];

    /** Traits that internal/apiwrite implements for each model. */
    private const PORTED_TRAITS = [Auditable::class, ClearsGlobalSearchCache::class, ScopedByAccessGrants::class];

    public static function json(): string
    {
        $models = [];
        foreach (glob(app_path('Models/*.php')) as $file) {
            $class = 'App\\Models\\'.basename($file, '.php');
            $reflection = new ReflectionClass($class);
            if ($reflection->isSubclassOf(Model::class) && ! $reflection->isAbstract()) {
                $models[Str::snake($reflection->getShortName())] = self::describe(new $class, $reflection);
            }
        }
        ksort($models);

        return json_encode($models, JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES | JSON_THROW_ON_ERROR)."\n";
    }

    private static function describe(Model $model, ReflectionClass $class): array
    {
        $traits = class_uses_recursive($model);
        $columns = Schema::getColumnListing($model->getTable());
        $casts = array_diff_key($model->getCasts(), [$model->getKeyName() => '']);
        ksort($casts);
        $safe = in_array(HasSafeStringAttribute::class, $traits, true);

        return array_filter([
            'class' => $class->getName(),
            'table' => $model->getTable(),
            'timestamps' => $model->usesTimestamps() && $model->getUpdatedAtColumn() !== null,
            'created_at' => $model->usesTimestamps(),
            'soft_deletes' => in_array(SoftDeletes::class, $traits, true),
            'public_id' => $class->isSubclassOf(BaseModel::class),
            'audited' => in_array(Auditable::class, $traits, true),
            'skip_created_changes' => $class->hasProperty('auditCreatedChanges') && ! $class->getProperty('auditCreatedChanges')->getValue($model),
            'audit_exclude' => $class->hasProperty('auditExclude') ? $class->getProperty('auditExclude')->getValue($model) : [],
            'hidden' => array_values(array_unique([...(get_class_vars($class->getName())['hidden'] ?? []), ...$model->getHidden()])),
            'casts' => $casts,
            'defaults' => array_diff_key($model->getAttributes(), [$model->getKeyName() => '']),
            'clears_search_cache' => in_array(ClearsGlobalSearchCache::class, $traits, true),
            'safe_strings' => $safe,
            'mutators' => array_values(array_filter($columns, function (string $column) use ($model, $safe): bool {
                if ($safe && $column === 'name') {
                    return self::file(new ReflectionMethod($model, 'customizeName')) !== self::file(new ReflectionMethod(HasSafeStringAttribute::class, 'customizeName'));
                }

                return $model->hasSetMutator($column) && ! ($safe && $column === 'description') || $model->hasAttributeSetMutator($column);
            })),
            'accessors' => array_values(array_filter($columns, fn (string $column): bool => $model->hasGetMutator($column) || $model->hasAttributeGetMutator($column))),
            'hooks' => self::hooks($class->getName()),
        ]);
    }

    private static function file(ReflectionMethod $method): string|false
    {
        return $method->getFileName();
    }

    /**
     * The model events with a listener that Go must port, as "event" => [files of the listeners].
     *
     * @return array<string, list<string>>
     */
    private static function hooks(string $class): array
    {
        $ported = array_map(fn (string $trait): string|false => (new ReflectionClass($trait))->getFileName(), self::PORTED_TRAITS);
        $ported[] = (new ReflectionClass(BaseModel::class))->getFileName();
        $hooks = [];
        foreach (self::EVENTS as $event) {
            foreach (Event::getFacadeRoot()->getRawListeners()["eloquent.$event: $class"] ?? [] as $listener) {
                $file = $listener instanceof Closure ? (new ReflectionFunction($listener))->getFileName() : null;
                if ($file !== null && ! in_array($file, $ported, true)) {
                    $hooks[$event][] = Str::after($file, base_path().'/');
                } elseif ($file === null) {
                    $hooks[$event][] = is_string($listener) ? $listener : 'listener';
                }
            }
        }

        return array_map(fn (array $files): array => array_values(array_unique($files)), $hooks);
    }
}
