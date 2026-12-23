<?php

namespace App\Services\ImageScan;

use App\Models\ImageSbom;
use App\Models\ImageScan;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Collection;

/**
 * The packages of the images a resource runs, from the stored package lists, with the SBOM downloads
 * (Livewire\ImageScan\Packages and components/image-scan/Packages.svelte).
 */
final class ResourcePackages
{
    /**
     * @param  list<string>  $types
     * @param  list<string>  $images  The selected image refs; refs that the resource no longer runs are dropped.
     * @return array{scans: Collection<int, ImageScan>, total: int, filtered: Collection<int, array{key: string, name: string, version: string, type: string, licenses: list<string>, purl: string, image: string}>, typeOptions: list<string>, imageOptions: list<string>, images: list<string>, showsImage: bool, truncated: bool, downloads: list<array{image: string, cyclonedx: string, spdx: string}>}
     */
    public static function for(Model $resource, string $resourceType, string $search, array $types, array $images): array
    {
        $scans = ResourceScans::current($resource, null, ['id', 'uuid', 'resource_type', 'resource_id', 'deployment_queue_id', 'image_sbom_id', 'image_ref', 'scanned_at'])
            ->filter(fn (ImageScan $scan): bool => $scan->image_sbom_id !== null)
            ->values();

        $sboms = ImageSbom::query()->whereIn('id', $scans->pluck('image_sbom_id')->unique())->get()->keyBy('id');

        $packages = $scans->flatMap(function (ImageScan $scan) use ($sboms): array {
            $sbom = $sboms->get($scan->image_sbom_id);

            return collect((array) $sbom?->packages)
                ->filter(fn ($row): bool => is_array($row))
                ->map(fn (array $row, int $index): array => [
                    'key' => $scan->uuid.'-'.$index,
                    'name' => (string) ($row['name'] ?? ''),
                    'version' => (string) ($row['version'] ?? ''),
                    'type' => (string) ($row['type'] ?? ''),
                    'licenses' => array_values(array_map('strval', (array) ($row['licenses'] ?? []))),
                    'purl' => (string) ($row['purl'] ?? ''),
                    'image' => (string) $scan->image_ref,
                ])
                ->all();
        })->values();

        $typeOptions = $packages->pluck('type')->filter()->unique()->sort()->values()->all();
        $imageOptions = $scans->pluck('image_ref')->map(fn ($ref): string => (string) $ref)->unique()->values()->all();
        $images = array_values(array_intersect($images, $imageOptions));
        $search = mb_strtolower(trim($search));
        $filtered = $packages
            ->when($types !== [], fn (Collection $rows) => $rows->filter(fn (array $row): bool => in_array($row['type'], $types, true)))
            ->when($images !== [], fn (Collection $rows) => $rows->filter(fn (array $row): bool => in_array($row['image'], $images, true)))
            ->when($search !== '', fn (Collection $rows) => $rows->filter(fn (array $row): bool => str_contains(mb_strtolower($row['name'].' '.$row['version'].' '.$row['purl']), $search)))
            ->sortBy([['name', 'asc'], ['version', 'asc']])
            ->values();

        $environment = $resource->getAttribute('environment');
        $routeName = "project.{$resourceType}.vulnerabilities.sbom";
        $parameters = [
            'project_uuid' => (string) data_get($environment, 'project.uuid'),
            'environment_uuid' => (string) data_get($environment, 'uuid'),
            "{$resourceType}_uuid" => (string) $resource->getAttribute('uuid'),
        ];

        return [
            'scans' => $scans,
            'total' => $packages->count(),
            'filtered' => $filtered,
            'typeOptions' => $typeOptions,
            'imageOptions' => count($imageOptions) > 1 ? $imageOptions : [],
            'images' => $images,
            'showsImage' => $scans->pluck('image_ref')->unique()->count() > 1,
            'truncated' => $sboms->contains(fn (ImageSbom $sbom): bool => (bool) $sbom->packages_truncated),
            'downloads' => $scans->map(fn (ImageScan $scan): array => [
                'image' => (string) $scan->image_ref,
                'cyclonedx' => route($routeName, [...$parameters, 'scan_uuid' => $scan->uuid, 'format' => 'cyclonedx']),
                'spdx' => route($routeName, [...$parameters, 'scan_uuid' => $scan->uuid, 'format' => 'spdx']),
            ])->all(),
        ];
    }
}
