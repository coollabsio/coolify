<?php

namespace App\Actions\Domains;

use App\Livewire\Project\Shared\ConfigurationChecker;
use DanHarrin\LivewireRateLimiting\Exceptions\TooManyRequestsException;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Database\UniqueConstraintViolationException;
use Livewire\Component;
use Throwable;

/**
 * What a domain action (app/Actions/Domains) did besides changing the database, so that the Livewire Domains
 * components and the Svelte Domains sections show the same result:
 * - the effects in order: toasts (Livewire dispatch('success'|'error'|'warning'|'info')), browser events
 *   (configurationChanged, close-modal, edit-domain-saved), the configuration checker refresh, and errors that the
 *   action caught like a Livewire `catch (\Throwable $e) { handleError($e, $this); }`;
 * - the outcome that needs the user: a domain conflict, a port warning, field errors, the DNS provider dialog.
 */
final class DomainResult
{
    /** @var list<array{kind: 'toast', type: string, message: string}|array{kind: 'event', name: string}|array{kind: 'checker'}|array{kind: 'handled', error: Throwable}> */
    private array $effects = [];

    /** @var array<string, string> Field errors (Livewire addError()), by field. */
    public array $fieldErrors = [];

    /** @var list<string> Fields that passed validation (Livewire validateOnly() resets their errors). */
    public array $validatedFields = [];

    /** @var array<int, array<string, mixed>>|null The conflicts of checkDomainUsage() when the save needs a confirmation. */
    public ?array $conflicts = null;

    /** The application port that needs the "Use a different port?" confirmation. */
    public ?int $unrecognizedPort = null;

    /** @var array{required: int, requested: ?int}|null The service port that needs the "Use a different port?" confirmation. */
    public ?array $portRequirement = null;

    /** Whether the action set the pending save (Livewire $pendingAction and the redirect service of a pending pair save). */
    public bool $pendingChanged = false;

    public ?string $pendingAction = null;

    public int|string|null $pendingRedirectTarget = null;

    /** @var array<int, array<string, mixed>>|null The DNS provider proposals when the action loaded them. */
    public ?array $dnsProviderProposals = null;

    /** Whether the action opens (true) or closes (false) the DNS provider dialog; null leaves it. */
    public ?bool $showDnsProviderModal = null;

    /** @var array<string, array{record_id: string, current: string, proposed: string}> DNS provider conflicts that the action found, by "hostname|zoneId". */
    public array $dnsConflicts = [];

    /** @var list<string> DNS provider conflicts that the action resolved or dropped, by "hostname|zoneId". */
    public array $resolvedDnsConflicts = [];

    /** @var list<string> URLs that the browser opens in new tabs (Cloudflare Domain Connect). */
    public array $openUrls = [];

    /** @var array<string, mixed> Other values for the caller (a generated host or URL, ...). */
    public array $data = [];

    public function toast(string $type, string $message): void
    {
        $this->effects[] = ['kind' => 'toast', 'type' => $type, 'message' => $message];
    }

    /**
     * A browser event without parameters: `configurationChanged` (Livewire listeners and the heading), `close-modal`,
     * `edit-domain-saved`.
     */
    public function event(string $name): void
    {
        $this->effects[] = ['kind' => 'event', 'name' => $name];
    }

    /** Livewire `dispatch('configurationChanged')->to(ConfigurationChecker::class)`. */
    public function refreshChecker(): void
    {
        $this->effects[] = ['kind' => 'checker'];
    }

    /** An error that the action caught where the Livewire component calls handleError($e, $this). */
    public function handled(Throwable $error): void
    {
        $this->effects[] = ['kind' => 'handled', 'error' => $error];
    }

    public function fieldError(string $field, string $message): void
    {
        $this->fieldErrors[$field] = $message;
    }

    public function validated(string $field): void
    {
        $this->validatedFields[] = $field;
        unset($this->fieldErrors[$field]);
    }

    public function pending(?string $action, int|string|null $redirectTarget = null): void
    {
        $this->pendingChanged = true;
        $this->pendingAction = $action;
        $this->pendingRedirectTarget = $redirectTarget;
    }

    /**
     * The toast when a queued DNS check finished: [type, message].
     *
     * @return array{0: string, 1: string}
     */
    public static function dnsCheckNotification(string $url, string $status): array
    {
        $host = parse_url($url, PHP_URL_HOST) ?: $url;

        return match ($status) {
            'ok' => ['success', "DNS is configured correctly for {$host}."],
            'failed' => ['error', "DNS is not configured for {$host}. Review the required DNS record. If you changed it recently, DNS propagation can take some time, so please try again later."],
            default => ['info', "DNS check skipped for {$host}."],
        };
    }

    public function needsConfirmation(): bool
    {
        return $this->conflicts !== null || $this->unrecognizedPort !== null || $this->portRequirement !== null;
    }

    /**
     * Sends the effects from a Livewire component, in order, like the component did before the logic moved here.
     */
    public function replay(Component $component): void
    {
        foreach ($this->effects as $effect) {
            match ($effect['kind']) {
                'toast' => $component->dispatch($effect['type'], $effect['message']),
                'event' => $component->dispatch($effect['name']),
                'checker' => $component->dispatch('configurationChanged')->to(ConfigurationChecker::class),
                'handled' => handleError($effect['error'], $component),
            };
        }
    }

    /**
     * The toasts for a Svelte section, in order: [type, title, description]. A handled error becomes the error toast
     * of handleError(); a missing model stays a 404, like handleError() does.
     *
     * @return list<array{0: string, 1: string, 2: string}>
     */
    public function toasts(): array
    {
        $titles = ['success' => 'Success', 'error' => 'Error', 'warning' => 'Warning', 'info' => 'Info'];
        $toasts = [];
        foreach ($this->effects as $effect) {
            if ($effect['kind'] === 'toast') {
                $toasts[] = [$effect['type'], $titles[$effect['type']] ?? 'Info', $effect['message']];
            } elseif ($effect['kind'] === 'handled') {
                $toasts[] = ['error', 'Error', self::errorMessage($effect['error'])];
            }
        }

        return $toasts;
    }

    /**
     * The browser events, in order, without duplicates.
     *
     * @return list<string>
     */
    public function events(): array
    {
        $events = [];
        foreach ($this->effects as $effect) {
            if ($effect['kind'] === 'event') {
                $events[] = $effect['name'];
            } elseif ($effect['kind'] === 'checker') {
                $events[] = 'configurationChanged';
            }
        }

        return array_values(array_unique($events));
    }

    /**
     * The message of handleError() for a Livewire component.
     */
    private static function errorMessage(Throwable $error): string
    {
        if ($error instanceof ModelNotFoundException) {
            abort(404);
        }

        return match (true) {
            $error instanceof TooManyRequestsException => "Too many requests. Please try again in {$error->secondsUntilAvailable} seconds.",
            $error instanceof UniqueConstraintViolationException => 'Duplicate entry found. Please use a different name.',
            default => $error->getMessage(),
        };
    }
}
