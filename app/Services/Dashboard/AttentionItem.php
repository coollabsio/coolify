<?php

namespace App\Services\Dashboard;

use Illuminate\Database\Eloquent\Model;

/**
 * One row of the "Needs attention" list of the dashboard, whatever its provider.
 */
final readonly class AttentionItem
{
    /**
     * @param  string  $key  Unique across providers.
     * @param  int  $urgency  0 is the most urgent.
     * @param  string  $badgeType  The type of `<x-status-badge>`.
     * @param  ?string  $icon  A reicon name, shown when there is no resource.
     * @param  ?Model  $resource  Shown with `<x-resource-logo>`.
     */
    public function __construct(
        public string $key,
        public int $urgency,
        public string $badgeType,
        public string $badgeLabel,
        public string $title,
        public ?string $subtitle = null,
        public ?string $url = null,
        public ?string $actionLabel = null,
        public ?string $icon = null,
        public ?Model $resource = null,
    ) {}
}
