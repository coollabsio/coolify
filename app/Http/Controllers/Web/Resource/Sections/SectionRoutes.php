<?php

namespace App\Http\Controllers\Web\Resource\Sections;

/**
 * A ResourceSection with its own mutation routes. See the contract in ResourceSection.
 */
interface SectionRoutes
{
    /**
     * Registers the routes of the section for one resource type. It runs inside the route group of that type in
     * routes/web.php, so URIs are relative to the resource and the route parameters are project_uuid, environment_uuid,
     * and application_uuid / database_uuid / service_uuid / workload_uuid / stack_uuid. Name the routes "project.{$type}.<section>.<action>".
     *
     * Example: Route::post('/tags', [self::class, 'add'])->name("project.{$type}.tags.add");
     *
     * @param  'application'|'database'|'service'|'cluster-application'|'cluster-stack'  $type
     */
    public static function routes(string $type): void;
}
