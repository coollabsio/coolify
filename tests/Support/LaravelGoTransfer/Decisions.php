<?php

namespace Tests\Support\LaravelGoTransfer;

use App\Services\ServerTransfer\ServerTransferCoverage;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\Schema;
use Illuminate\Support\Str;

/**
 * The transfer decisions that backend/internal/servertransfer/decisions.json has for the Go port: every
 * transferred model with its columns and the columns that the bundle leaves out, and every model that stays.
 */
final class Decisions
{
    public const FILE = 'backend/internal/servertransfer/decisions.json';

    /** @return array{transferred: array<string, array<string, list<string>>>, not_transferred: list<string>} */
    public static function current(): array
    {
        $transferred = [];
        foreach (array_keys(ServerTransferCoverage::TRANSFERRED) as $class) {
            /** @var Model $model */
            $model = new $class;
            $left = array_keys(ServerTransferCoverage::NOT_EXPORTED_COLUMNS[$class] ?? []);
            sort($left);
            $transferred[Str::snake(class_basename($class))] = [
                'columns' => Schema::getColumnListing($model->getTable()),
                'fillable' => $model->getFillable(),
                'left_out' => $left,
            ];
        }
        ksort($transferred);
        $stays = array_map(fn (string $class): string => Str::snake(class_basename($class)), array_keys(ServerTransferCoverage::NOT_TRANSFERRED));
        sort($stays);

        return ['transferred' => $transferred, 'not_transferred' => $stays];
    }

    /** @return array{transferred: array<string, array<string, list<string>>>, not_transferred: list<string>} */
    public static function ported(): array
    {
        return json_decode((string) file_get_contents(base_path(self::FILE)), true, flags: JSON_THROW_ON_ERROR);
    }

    public static function write(): void
    {
        file_put_contents(base_path(self::FILE), json_encode(self::current(), JSON_PRETTY_PRINT | JSON_UNESCAPED_SLASHES)."\n");
    }
}
