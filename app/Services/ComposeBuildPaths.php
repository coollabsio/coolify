<?php

namespace App\Services;

/**
 * The local paths that a build of a Docker Compose file reads: contexts, Dockerfiles, and the files of secrets.
 * A preview that can come from a fork gets the Compose file of the base branch, but the fork decides what these
 * paths are, for example a symbolic link to a place outside of the checkout.
 */
class ComposeBuildPaths
{
    /**
     * Remote and absolute paths are not in the list.
     *
     * @param  array<mixed>  $compose
     * @return list<string> as written in the file, relative to the project directory
     */
    public static function of(array $compose): array
    {
        $paths = [];
        foreach (is_array($compose['services'] ?? null) ? $compose['services'] : [] as $service) {
            $build = is_array($service) ? ($service['build'] ?? null) : null;
            if (is_string($build)) {
                $build = ['context' => $build];
            }
            if (! is_array($build)) {
                continue;
            }
            $context = $build['context'] ?? '.';
            $dockerfile = $build['dockerfile'] ?? 'Dockerfile';
            $paths[] = $context;
            if (is_string($context) && is_string($dockerfile) && ! isset($build['dockerfile_inline'])) {
                $paths[] = str_starts_with($dockerfile, '/') ? $dockerfile : rtrim($context, '/').'/'.$dockerfile;
            }
            $contexts = is_array($build['additional_contexts'] ?? null) ? $build['additional_contexts'] : [];
            foreach ($contexts as $additional) {
                $paths[] = array_is_list($contexts) && is_string($additional) ? str($additional)->after('=')->value() : $additional;
            }
        }
        if ($paths !== []) {
            foreach (is_array($compose['secrets'] ?? null) ? $compose['secrets'] : [] as $secret) {
                $paths[] = is_array($secret) ? ($secret['file'] ?? null) : null;
            }
        }

        return array_values(array_unique(array_filter($paths, fn (mixed $path): bool => is_string($path) && $path !== ''
            && preg_match('~^/|^[a-z][a-z0-9+.-]*://|^git@|^(service|target):~i', $path) !== 1)));
    }

    /**
     * Shell that prints `inside`, or `outside` and the first path that leaves the checkout. A path that does not exist
     * fails in the build. Docker Compose removes `..` from the text of a path before it follows links, so each path is
     * also checked in that form.
     *
     * @param  list<string>  $paths
     */
    public static function outsideScript(string $checkoutDirectory, string $projectDirectory, array $paths): string
    {
        $words = collect($paths)
            ->flatMap(fn (string $path): array => [$path, self::withoutParentSegments("{$projectDirectory}/{$path}")])
            ->unique()
            ->map(fn (string $path): string => escapeshellarg($path))
            ->implode(' ');

        return 'root=$(realpath '.escapeshellarg($checkoutDirectory).') && cd '.escapeshellarg($projectDirectory)." && found=inside && for path in {$words}; do "
            .'if [ -e "$path" ] || [ -L "$path" ]; then real=$(realpath "$path" 2>/dev/null); case "$real/" in "$root"/*) ;; *) found="outside $path"; break ;; esac; fi; '
            .'done && echo "$found"';
    }

    private static function withoutParentSegments(string $path): string
    {
        $segments = [];
        foreach (explode('/', $path) as $segment) {
            if ($segment === '..') {
                array_pop($segments);
            } elseif ($segment !== '' && $segment !== '.') {
                $segments[] = $segment;
            }
        }

        return '/'.implode('/', $segments);
    }
}
