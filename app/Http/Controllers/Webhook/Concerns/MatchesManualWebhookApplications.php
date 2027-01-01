<?php

namespace App\Http\Controllers\Webhook\Concerns;

use App\Models\Application;
use App\Models\NodeWorkload;
use Illuminate\Database\Eloquent\Builder;
use Illuminate\Http\Response;
use Illuminate\Support\Collection;

trait MatchesManualWebhookApplications
{
    use ThrottlesManualWebhookFailures;

    protected function manualWebhookRepositoryFullName(mixed $fullName): ?string
    {
        if (! is_string($fullName)) {
            return null;
        }

        $fullName = trim($fullName, " \t\n\r\0\x0B/");

        if ($fullName === '') {
            return null;
        }

        if (! preg_match('/\A~?[A-Za-z0-9_.-]+(?:\/[A-Za-z0-9_.-]+)+\z/', $fullName)) {
            return null;
        }

        $fullName = $this->normalizeManualWebhookRepositoryPath($fullName);

        // Removing the ".git" suffix must not leave an empty last segment ("owner/.git").
        return str_ends_with($fullName, '/') ? null : $fullName;
    }

    /**
     * @return Collection<int, Application|NodeWorkload>
     */
    protected function manualWebhookApplications(Builder $query, string $fullName): Collection
    {
        // A stored repository is trimmed and has no query or fragment, so in
        // every form that manualWebhookRepositoryMatches() accepts, the name
        // starts the value or follows "/" or ":" and, apart from trailing
        // slashes, ends it or is followed by ".git" only. The database matches
        // at these boundaries: the name comes from an unauthenticated payload,
        // and a substring match would load most applications of the instance
        // for a name such as "m/o" (github.com/o...). The full match stays in PHP.
        $name = str_replace('_', '\\_', mb_strtolower($fullName));

        // Applications that are not Git based (Application::git_based()) all
        // store the same placeholder repository, so its name would load them all.
        // Cluster applications have no placeholder and no such columns.
        if ($query->getModel() instanceof Application) {
            $query->where('build_pack', '!=', 'dockerimage')
                ->where(fn (Builder $query) => $query->whereNull('dockerfile')->orWhere('dockerfile', ''));
        }

        return $query->where(function (Builder $query) use ($name): void {
            foreach (['', '%/', '%:'] as $before) {
                foreach (['', '.git'] as $after) {
                    $query->orWhereRaw("RTRIM(LOWER(git_repository), '/') LIKE ? ESCAPE '\\'", [$before.$name.$after]);
                }
            }
        })
            ->get()
            ->filter(fn (Application|NodeWorkload $application): bool => $this->manualWebhookRepositoryMatches($application->git_repository, $fullName))
            ->values();
    }

    protected function manualWebhookRepositoryMatches(?string $gitRepository, string $fullName): bool
    {
        $repositoryPath = $this->canonicalManualWebhookRepository($gitRepository);

        if ($repositoryPath === null) {
            return false;
        }

        // Git hosts (GitHub, GitLab, Gitea, Bitbucket) treat owner/repo names
        // case-insensitively, so compare the canonical paths case-insensitively.
        $fullName = mb_strtolower($fullName);
        $repositoryPath = mb_strtolower($repositoryPath);

        // A self-hosted Git host can serve repositories under a sub-path
        // (https://example.com/gitea/owner/repo), which is not part of the
        // repository name in the webhook payload.
        return $repositoryPath === $fullName || str_ends_with($repositoryPath, '/'.$fullName);
    }

    /**
     * @return array{status: string, message: string}
     */
    protected function unauthenticatedManualWebhookFailurePayload(): array
    {
        return [
            'status' => 'failed',
            'message' => 'No matching application or invalid signature.',
        ];
    }

    /**
     * Respond to a delivery that matched no application. No secret is tested,
     * so nothing is counted, and the reply is the same as for a wrong secret.
     */
    protected function unauthenticatedManualWebhookResponse(): Response
    {
        return response([$this->unauthenticatedManualWebhookFailurePayload()]);
    }

    /**
     * Return the authorized payloads. When no matched application authorized
     * the delivery, count the failed secret checks and respond with 429 if a
     * matched application is locked, or with the neutral failure otherwise.
     *
     * Failures are counted only then, so a valid delivery for one application
     * does not count against another application of the same repository.
     *
     * @param  string  $attempt  Attempt identity from manualWebhookTokenAttempt() or manualWebhookSignedPayloadAttempt().
     */
    protected function manualWebhookResponse(Collection $payloads, string $attempt): Response
    {
        $failure = $this->unauthenticatedManualWebhookFailurePayload();
        $authorizedPayloads = $payloads
            ->reject(fn (array $payload): bool => $payload === $failure
                || array_key_exists(self::MANUAL_WEBHOOK_FAILED_MARKER, $payload)
                || array_key_exists(self::MANUAL_WEBHOOK_LOCKED_MARKER, $payload))
            ->values();
        if ($authorizedPayloads->isNotEmpty() || $payloads->isEmpty()) {
            return response($authorizedPayloads);
        }

        $payloads->pluck(self::MANUAL_WEBHOOK_FAILED_MARKER)->filter()->unique()
            ->each(fn (string $failureKey) => $this->recordManualWebhookFailure($failureKey, $attempt));

        $lockedKey = $payloads->pluck(self::MANUAL_WEBHOOK_LOCKED_MARKER)->filter()->first();

        return is_string($lockedKey)
            ? $this->tooManyManualWebhookFailuresResponse($lockedKey)
            : $this->unauthenticatedManualWebhookResponse();
    }

    protected function canonicalManualWebhookRepository(?string $gitRepository): ?string
    {
        if (! is_string($gitRepository)) {
            return null;
        }

        $gitRepository = trim($gitRepository);

        if ($gitRepository === '') {
            return null;
        }

        $path = null;
        $parts = parse_url($gitRepository);

        if (is_array($parts) && isset($parts['scheme'])) {
            $path = data_get($parts, 'path');
        } elseif (($scp = parseScpStyleGitUrl($gitRepository)) !== null) {
            $path = $scp['path'];
        } else {
            $path = $gitRepository;
        }

        if (! is_string($path) || $path === '') {
            return null;
        }

        return $this->normalizeManualWebhookRepositoryPath($path);
    }

    protected function normalizeManualWebhookRepositoryPath(string $path): string
    {
        $path = trim($path);
        $path = strtok($path, '?#') ?: $path;
        $path = trim($path, '/');
        $path = preg_replace('/\.git\z/i', '', $path) ?? $path;

        return $path;
    }
}
