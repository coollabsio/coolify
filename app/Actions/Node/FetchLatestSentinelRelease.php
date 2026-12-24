<?php

namespace App\Actions\Node;

use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Str;
use Lorisleiva\Actions\Concerns\AsAction;
use Throwable;

/**
 * Resolves the host Sentinel that Coolify installs: the `sentinel-host` entry of the followed channel in versions.json,
 * so a Sentinel release reaches Nodes without a Coolify release. A digest on `constants.sentinel.host_image` pins one image instead.
 * Returns null when host Sentinel is disabled or neither is valid, so no upgrade is offered.
 */
class FetchLatestSentinelRelease
{
    use AsAction;

    public const CACHE_KEY = 'sentinel-host:latest-release';

    private const VERSION_PATTERN = '/\A(0|[1-9]\d*)\.(0|[1-9]\d*)\.(0|[1-9]\d*)\z/';

    private const DIGEST_PATTERN = '/\Asha256:[a-f0-9]{64}\z/';

    /** @return array{version: string, digest: string, image: string}|null */
    public function handle(): ?array
    {
        if (! nodesEnabled()) {
            return null;
        }

        $pinned = self::pinned();
        if ($pinned !== null) {
            return $pinned;
        }

        $cached = Cache::remember(self::CACHE_KEY, now()->addMinutes(10), function (): array {
            try {
                $response = Http::connectTimeout(3)->timeout(5)->get(config('constants.coolify.versions_url'));

                return ['release' => $response->successful() ? self::parse($response->json()) : null];
            } catch (Throwable) {
                return ['release' => null];
            }
        });
        $release = data_get($cached, 'release');
        if (! is_array($release)) {
            return null;
        }

        return [...$release, 'image' => self::image($release['digest'])];
    }

    /** @return array{version: string, digest: string, image: string}|null */
    public static function pinned(): ?array
    {
        $image = config('constants.sentinel.host_image');
        $version = config('constants.sentinel.host_version');
        if (! is_string($image) || ! preg_match('/@(sha256:[a-f0-9]{64})\z/', $image, $matches) || ! self::isStableVersion($version)) {
            return null;
        }

        return ['version' => $version, 'digest' => $matches[1], 'image' => $image];
    }

    /** The version with the image tag when the image has one, for example `1.1.8 (main-3f7be66)`. */
    public static function label(?string $version, mixed $image): ?string
    {
        if ($version === null) {
            return null;
        }
        $tag = is_string($image) && preg_match('/:([a-zA-Z0-9._-]+)\z/', Str::before($image, '@'), $matches) ? $matches[1] : null;

        return $tag === null ? $version : "{$version} ({$tag})";
    }

    /** @return array{version: string, digest: string}|null */
    public static function parse(mixed $versions): ?array
    {
        if (! is_array($versions)) {
            return null;
        }
        $release = data_get($versions, newest_update_channel($versions).'.sentinel-host');
        $version = data_get($release, 'version');
        $digest = data_get($release, 'digest');
        if (! self::isStableVersion($version) || ! is_string($digest) || ! preg_match(self::DIGEST_PATTERN, $digest)) {
            return null;
        }

        return ['version' => $version, 'digest' => $digest];
    }

    public static function isStableVersion(mixed $version): bool
    {
        return is_string($version) && preg_match(self::VERSION_PATTERN, $version) === 1;
    }

    public static function image(string $digest): string
    {
        return rtrim((string) config('constants.sentinel.host_repository'), '/').'@'.$digest;
    }

    /**
     * An upgrade is available when the release is valid and the running version is older or not a release
     * version (for example `main` or `1.0.2-dev+abc`). An unknown version means Sentinel never reported one.
     * A `main-<sha>` image reports only its Cargo version, so with the same version the installed image decides.
     *
     * @param  array{version: string, image?: string}|null  $release
     */
    public static function isUpgradeAvailable(?string $runningVersion, ?array $release, ?string $installedImage = null): bool
    {
        if ($release === null || ! self::isStableVersion($release['version'] ?? null) || blank($runningVersion)) {
            return false;
        }
        if (! self::isStableVersion($runningVersion) || version_compare($runningVersion, $release['version'], '<')) {
            return true;
        }

        return filled($installedImage) && isset($release['image'])
            && version_compare($runningVersion, $release['version'], '=')
            && self::imageIdentity($installedImage) !== self::imageIdentity($release['image']);
    }

    /** The digest of an image when it has one, so `repo:1.1.10@sha256:x` and `repo@sha256:x` are the same image. */
    private static function imageIdentity(string $image): string
    {
        return preg_match('/@(sha256:[a-f0-9]{64})\z/', $image, $matches) ? $matches[1] : $image;
    }
}
