<?php

namespace App\Services\DeployTriggers\Git;

use App\Services\DeployTriggers\AffectedRunnerException;
use App\Services\DeployTriggers\Contract\AffectedContractException;
use App\Services\DeployTriggers\Contract\EvaluateRequest;
use App\Services\DeployTriggers\Contract\Sha;
use App\Services\DeployTriggers\GitAccess;
use App\Services\DeployTriggers\Resolution\RepoPath;
use App\Services\DeployTriggers\Resolution\RepositorySnapshot;
use App\Services\DeployTriggers\Resolution\TriggerSetBuilder;
use App\Services\DeployTriggers\Resolution\WidenException;
use Closure;
use Illuminate\Support\Facades\Cache;

/**
 * The mirror reads of one push evaluation. Each read is one short-lived container run.
 */
final class MirrorSession
{
    private readonly MirrorScript $script;

    private ?RepositorySnapshot $snapshot = null;

    /**
     * @param  Closure(string): string  $redact
     */
    public function __construct(
        private readonly MirrorGit $git,
        GitAccess $access,
        private readonly EvaluateRequest $request,
        private readonly Closure $redact,
    ) {
        $this->script = new MirrorScript($git, $access, $request->mirrorKey, ($request->limits ?? EvaluateRequest::defaultLimits())['max_mirror_bytes']);
    }

    /**
     * @param  list<string>  $bases
     * @param  array<string, string>  $mergeBases  key => ref
     * @return array{after: string, diffs: array<string, array{base: ?string, files: ?list<string>, symlinks: list<string>}>}
     */
    public function fetchAndDiff(array $bases, array $mergeBases): array
    {
        if (Cache::has($this->tooLargeKey())) {
            throw new AffectedRunnerException('The repository is larger than the limit of push evaluation, so pushes deploy.');
        }
        $output = $this->run($this->script->fetchAndDiff($this->request->after, $this->request->fetchRefs, $bases, $mergeBases), GitEvaluator::FETCH_TIMEOUT_SECONDS);
        $after = $output->first('AFTER')[0] ?? null;
        if (! Sha::isValid($after) || ($this->request->after !== null && $after !== $this->request->after)) {
            throw new AffectedContractException('The git mirror reported an invalid commit.');
        }

        $diffs = [];
        foreach ($output->all('DIFF') as [$key, $base, $payload]) {
            $diff = $payload === '-' ? null : MirrorOutput::rawDiff(MirrorOutput::payload($payload));
            $diffs[$key] = [
                'base' => Sha::isValid($base) ? $base : null,
                'files' => $diff['files'] ?? null,
                'symlinks' => $diff['symlinks'] ?? [],
            ];
        }

        return ['after' => $after, 'diffs' => $diffs];
    }

    public function snapshot(string $after, int $maxEntries): RepositorySnapshot
    {
        if ($this->snapshot !== null) {
            return $this->snapshot;
        }

        $wanted = [];
        foreach ($this->request->applications as $input) {
            array_push($wanted, ...TriggerSetBuilder::wantedPaths($input));
        }
        $output = $this->run($this->script->tree($after, array_values(array_unique($wanted))), GitEvaluator::READ_TIMEOUT_SECONDS);
        $entries = MirrorOutput::tree($output->requiredPayload('TREE'));
        if (count($entries) > $maxEntries) {
            throw new WidenException('The repository has too many files to resolve which of them affect the application, so it deploys.');
        }

        $blobs = MirrorOutput::blobs($output->requiredPayload('BLOBS'));
        $loader = function (array $oids) use (&$blobs): array {
            $missing = array_values(array_diff($oids, array_keys($blobs)));
            if ($missing !== []) {
                $loaded = $this->run($this->script->blobs($missing), GitEvaluator::READ_TIMEOUT_SECONDS);
                $blobs += MirrorOutput::blobs($loaded->requiredPayload('BLOBS'));
                if (array_diff($missing, array_keys($blobs)) !== []) {
                    throw new AffectedContractException('The git mirror did not return the contents of a file.');
                }
            }

            return array_intersect_key($blobs, array_flip($oids));
        };

        return $this->snapshot = new RepositorySnapshot($entries, $loader);
    }

    /**
     * For each application, the packages whose name or directory occurs in a text file of its own packages.
     * One search covers every application.
     *
     * @param  array<string, array{directories: list<string>, packages: array<string, string>, needles: array<string, list<string>>}>  $applications
     * @return array<string, array<string, string>>|null null when there are too many files to search, too many matches, or malformed output
     */
    public function references(string $after, array $applications, int $maxFiles): ?array
    {
        $directories = [];
        $needles = [];
        foreach ($applications as $id => $application) {
            array_push($directories, ...$application['directories']);
            foreach ($application['packages'] as $name => $directory) {
                $applications[$id]['needles'][$name] ??= [$name, $directory];
                array_push($needles, ...$applications[$id]['needles'][$name]);
            }
        }

        $needles = array_values(array_unique($needles));
        $maxBytes = $this->request->limits['max_reference_bytes'] ?? EvaluateRequest::DEFAULT_MAX_REFERENCE_BYTES;
        $output = $this->run($this->script->grep($after, array_values(array_unique($directories)), $needles, $maxFiles, $maxBytes), GitEvaluator::READ_TIMEOUT_SECONDS);
        if (($output->first('GREP')[0] ?? null) === '-') {
            return null;
        }

        $found = self::grepMatches($output->requiredPayload('GREP'), $after);
        if ($found === null) {
            return null;
        }

        $result = [];
        foreach ($applications as $id => $application) {
            $result[$id] = array_filter($application['packages'], fn (string $directory, string $name): bool => collect($found)->contains(
                fn (array $match): bool => in_array($match[1], $application['needles'][$name], true)
                    && collect($application['directories'])->contains(fn (string $own): bool => RepoPath::isWithin($match[0], $own)),
            ), ARRAY_FILTER_USE_BOTH);
        }

        return $result;
    }

    /**
     * The unique [path, match] pairs of `git grep -z -o` output: records of `<after>:<path>\0<match>\n`.
     * A path can contain newlines, so each record is read up to its NUL first.
     *
     * @return list<array{0: string, 1: string}>|null null when the output does not have this framing
     */
    private static function grepMatches(string $grep, string $after): ?array
    {
        $prefix = "{$after}:";
        $found = [];
        $offset = 0;
        $length = strlen($grep);
        while ($offset < $length) {
            $separator = strpos($grep, "\0", $offset);
            $end = $separator === false ? false : strpos($grep, "\n", $separator);
            if ($end === false || substr_compare($grep, $prefix, $offset, strlen($prefix)) !== 0) {
                return null;
            }
            $path = substr($grep, $offset + strlen($prefix), $separator - $offset - strlen($prefix));
            $found[$path."\0".substr($grep, $separator + 1, $end - $separator - 1)] = true;
            $offset = $end + 1;
        }

        return array_map(fn (string $key): array => explode("\0", $key, 2), array_keys($found));
    }

    private function run(string $script, int $timeout): MirrorOutput
    {
        try {
            return MirrorOutput::parse($this->git->run($script, $timeout), $this->redact);
        } catch (AffectedRunnerException $exception) {
            if (str_contains($exception->getMessage(), 'larger than the limit')) {
                Cache::put($this->tooLargeKey(), true, now()->addDay());
            }

            throw new AffectedRunnerException(($this->redact)($exception->getMessage()));
        }
    }

    private function tooLargeKey(): string
    {
        return 'deploy-triggers:mirror-too-large:'.$this->request->mirrorKey;
    }
}
