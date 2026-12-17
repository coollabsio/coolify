<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Http\Controllers\Web\ImageScan\ScanSettingsController;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\Request;

/**
 * The Vulnerabilities section of applications, databases, and services: the image-scan Livewire components
 * Vulnerabilities, Packages, and ScanSettings of the resource, as components/image-scan/{Vulnerabilities,Packages,
 * ScanSettings}.svelte (components/resource/sections/Vulnerabilities.svelte). Their data and mutations go to
 * Web\ImageScan\ResourceVulnerabilitiesController and ScanSettingsController, which authorize each request like the
 * Livewire components.
 */
class VulnerabilitiesSection implements ResourceSection
{
    public static function routeNames(): array
    {
        return ['project.application.vulnerabilities', 'project.database.vulnerabilities', 'project.service.vulnerabilities'];
    }

    public static function component(): string
    {
        return 'Vulnerabilities';
    }

    public static function props(Model $resource, Request $request): array
    {
        $type = str($request->route()->getName())->after('project.')->before('.')->value();

        return [
            'resourceType' => $type,
            'resourceUuid' => $resource->uuid,
            // <livewire:image-scan.scan-settings scope-type="{type}" :scope-uuid="$resource->uuid" />
            'scanSettings' => ScanSettingsController::props($type, $resource->uuid),
        ];
    }
}
