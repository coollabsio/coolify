<?php

namespace App\Http\Controllers\Web\Resource;

use App\Http\Controllers\Web\Resource\Sections\ResourceSection;
use App\Http\Controllers\Web\Resource\Sections\SectionRoutes;
use App\Models\NodeWorkload;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Support\Facades\File;
use ReflectionClass;

/**
 * The sections in app/Http/Controllers/Web/Resource/Sections/ (classes that implement ResourceSection), by route name.
 */
final class ResourceSections
{
    private const CLUSTER_GENERAL_ROUTE = 'project.cluster-application.show';

    /** In routeNames(): 'project.cluster-application.show@database' is the General page of a cluster database. */
    public const DATABASE_SUFFIX = '@database';

    /** @var array<string, class-string<ResourceSection>>|null */
    private static ?array $byRouteName = null;

    /** @var list<class-string<ResourceSection>>|null */
    private static ?array $classes = null;

    /**
     * The section of a route. The General page of a cluster database has the route name of a cluster application, so
     * its section names the route with DATABASE_SUFFIX.
     *
     * @return class-string<ResourceSection>|null
     */
    public static function forRoute(?string $routeName, ?Model $resource = null): ?string
    {
        if ($routeName === null) {
            return null;
        }
        if ($routeName === self::CLUSTER_GENERAL_ROUTE && $resource instanceof NodeWorkload && $resource->isDatabase()) {
            return self::map()[$routeName.self::DATABASE_SUFFIX] ?? null;
        }

        return self::map()[$routeName] ?? null;
    }

    public static function has(?string $routeName): bool
    {
        return self::forRoute($routeName) !== null
            || ($routeName === self::CLUSTER_GENERAL_ROUTE && isset(self::map()[$routeName.self::DATABASE_SUFFIX]));
    }

    /**
     * Registers the mutation routes of every section (SectionRoutes) for one resource type. routes/web.php calls it
     * inside the route group of the type. A cluster type gets only the routes of the sections that render one of its
     * pages (routeNames()); the sections of applications, databases, and services share the pages of all three types.
     *
     * @param  'application'|'database'|'service'|'cluster-application'|'cluster-stack'  $type
     */
    public static function routes(string $type): void
    {
        foreach (self::classes() as $class) {
            if (is_subclass_of($class, SectionRoutes::class) && self::supportsType($class, $type)) {
                $class::routes($type);
            }
        }
    }

    /**
     * @param  class-string<ResourceSection>  $class
     */
    private static function supportsType(string $class, string $type): bool
    {
        $rendersPageOf = fn (string $type): bool => collect($class::routeNames())
            ->contains(fn (string $routeName): bool => str_starts_with($routeName, "project.{$type}."));

        return ConfigurationResource::isClusterType($type)
            ? $rendersPageOf($type)
            : collect(['application', 'database', 'service'])->contains($rendersPageOf);
    }

    /**
     * @return array<string, class-string<ResourceSection>>
     */
    private static function map(): array
    {
        if (self::$byRouteName === null) {
            $map = [];
            foreach (self::classes() as $class) {
                foreach ($class::routeNames() as $routeName) {
                    $map[$routeName] = $class;
                }
            }
            self::$byRouteName = $map;
        }

        return self::$byRouteName;
    }

    /**
     * @return list<class-string<ResourceSection>>
     */
    private static function classes(): array
    {
        if (self::$classes === null) {
            $classes = [];
            foreach (File::files(__DIR__.'/Sections') as $file) {
                if ($file->getExtension() !== 'php') {
                    continue;
                }
                $class = __NAMESPACE__.'\\Sections\\'.$file->getBasename('.php');
                if (class_exists($class) && is_subclass_of($class, ResourceSection::class) && ! (new ReflectionClass($class))->isAbstract()) {
                    $classes[] = $class;
                }
            }
            sort($classes);
            self::$classes = $classes;
        }

        return self::$classes;
    }
}
