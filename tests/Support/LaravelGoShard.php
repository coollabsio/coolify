<?php

namespace Tests\Support;

/**
 * Splits the case files of a comparison between CI jobs. LARAVEL_GO_SHARD="2/4" is the second of four parts.
 */
final class LaravelGoShard
{
    /**
     * @param  list<string>  $files
     * @return list<string> the files of this part, or all files without LARAVEL_GO_SHARD
     */
    public static function of(array $files): array
    {
        if (! $shard = getenv('LARAVEL_GO_SHARD')) {
            return $files;
        }
        if (preg_match('~^([1-9]\d?)/([1-9]\d?)$~', $shard, $match) !== 1 || $match[1] > $match[2]) {
            throw new \InvalidArgumentException("LARAVEL_GO_SHARD has the form 1/4, not [$shard].");
        }

        return array_values(array_filter($files, fn (int $index): bool => $index % (int) $match[2] === (int) $match[1] - 1, ARRAY_FILTER_USE_KEY));
    }
}
