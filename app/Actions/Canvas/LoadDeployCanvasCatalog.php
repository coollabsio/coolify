<?php

namespace App\Actions\Canvas;

use Lorisleiva\Actions\Concerns\AsAction;

/**
 * The page data of the deploy canvas (Livewire\DeployCanvas and Web\Canvas\CanvasController::deploy()): the one-click
 * service templates and the logos of the steps.
 */
class LoadDeployCanvasCatalog
{
    use AsAction;

    /**
     * @return array{serviceTemplates: list<array{0: string, 1: string}>, serviceLogos: array<string, array{0: string, 1: string, 2: ?string}>, resourceLogos: array<string, string>}
     */
    public function handle(): array
    {
        return [
            'serviceTemplates' => $this->serviceTemplates(),
            'serviceLogos' => $this->serviceLogos(),
            'resourceLogos' => $this->resourceLogos(),
        ];
    }

    /**
     * The versioned URLs of the logos in public/svgs/resources for the step icons: name => URL.
     *
     * @return array<string, string>
     */
    private function resourceLogos(): array
    {
        return collect(glob(public_path('svgs/resources/*.svg')) ?: [])
            ->mapWithKeys(fn (string $path): array => [basename($path, '.svg') => resource_logo_url(basename($path, '.svg'))])
            ->all();
    }

    /**
     * Service template logos for the Service step icon, as resource_logo() shows them:
     * template key => [logo URL, CDN fallback URL, dark theme logo URL]. Templates without a logo are left out.
     *
     * @return array<string, array{0: string, 1: string, 2: ?string}>
     */
    private function serviceLogos(): array
    {
        return get_service_templates()
            ->map(fn ($template): mixed => data_get($template, 'logo'))
            ->filter(fn (mixed $logo): bool => is_string($logo) && $logo !== '' && basename($logo) !== 'default.webp')
            ->map(function (string $logo): array {
                $urls = service_logo_urls($logo);

                return [$urls['logo'], $urls['logo_cdn_url'], $urls['logo_dark']];
            })
            ->all();
    }

    /**
     * One-click service templates for the Service step: the keys that the
     * services API accepts, with the names of the New resource page.
     *
     * @return list<array{0: string, 1: string}>
     */
    private function serviceTemplates(): array
    {
        return get_service_templates()->keys()
            ->map(fn ($key): array => [(string) $key, str((string) $key)->headline()->value()])
            ->sortBy(fn (array $template): string => strtolower($template[1]))
            ->values()
            ->all();
    }
}
