<?php

namespace App\Http\Controllers\Web\Resource;

use App\Http\Controllers\Web\Resource\Sections\ResourceSection;
use App\Http\Controllers\Web\Resource\Sections\SectionRoutes;
use Illuminate\Support\Facades\File;
use ReflectionClass;

/**
 * The sections in app/Http/Controllers/Web/Resource/Sections/ (classes that implement ResourceSection), by route name.
 */
final class ResourceSections
{
    /** @var array<string, class-string<ResourceSection>>|null */
    private static ?array $byRouteName = null;

    /** @var list<class-string<ResourceSection>>|null */
    private static ?array $classes = null;

    /**
     * @return class-string<ResourceSection>|null
     */
    public static function forRoute(?string $routeName): ?string
    {
        return $routeName === null ? null : (self::map()[$routeName] ?? null);
    }

    public static function has(?string $routeName): bool
    {
        return self::forRoute($routeName) !== null;
    }

    /**
     * Registers the mutation routes of every section (SectionRoutes) for one resource type. routes/web.php calls it
     * inside the route group of the type.
     *
     * @param  'application'|'database'|'service'  $type
     */
    public static function routes(string $type): void
    {
        foreach (self::classes() as $class) {
            if (is_subclass_of($class, SectionRoutes::class)) {
                $class::routes($type);
            }
        }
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
