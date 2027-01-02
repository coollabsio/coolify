<?php

namespace App\Traits;

use App\Models\ResourceLink;

/**
 * Deletes the links of the environment canvas together with the resource at one of their ends.
 */
trait HasResourceLinks
{
    public static function bootHasResourceLinks(): void
    {
        static::deleted(function ($model): void {
            foreach (['source', 'target'] as $end) {
                ResourceLink::query()->where("{$end}_type", $model->getMorphClass())->where("{$end}_id", $model->getKey())->delete();
            }
        });
    }
}
