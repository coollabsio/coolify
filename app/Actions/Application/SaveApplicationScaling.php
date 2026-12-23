<?php

namespace App\Actions\Application;

use App\Enums\LoadBalancerStrategy;
use App\Models\Application;
use Lorisleiva\Actions\Concerns\AsAction;

/**
 * Saves the replicas and the load balancer of an application (Scaling page). Used by Livewire
 * Project\Application\Scaling and Sections\ScalingSection. The caller authorizes `update` and validates the input
 * with rules() (after usedCookieName()).
 */
class SaveApplicationScaling
{
    use AsAction;

    /** The choices of the "Keep the cookie for" listbox: seconds => label ('' is the browser session). */
    public const STICKY_SESSION_DURATIONS = [
        '' => 'Browser session',
        '3600' => '1 hour',
        '86400' => '1 day',
        '2592000' => '30 days',
    ];

    /**
     * @return array<string, list<string>>
     */
    public static function rules(): array
    {
        return [
            'replicas' => ['required', 'integer', 'min:1', 'max:'.Application::MAX_REPLICAS],
            'stickySessionCookieName' => ['nullable', 'max:64', 'regex:'.Application::STICKY_SESSION_COOKIE_NAME_PATTERN],
            'stickySessionMaxAge' => ['nullable', 'integer', 'min:'.Application::MIN_STICKY_SESSION_MAX_AGE, 'max:'.Application::MAX_STICKY_SESSION_MAX_AGE],
        ];
    }

    /**
     * @return array<string, string>
     */
    public static function messages(): array
    {
        return [
            'stickySessionCookieName.max' => 'Use at most 64 characters.',
            'stickySessionCookieName.regex' => 'Use lowercase letters, digits, - and _, and start with a letter.',
        ];
    }

    /**
     * The cookie name field is hidden or disabled when sticky sessions are not used, so its value must not block a
     * save: the saved name is kept.
     */
    public static function usedCookieName(Application $application, int|string $replicas, LoadBalancerStrategy $strategy, bool $isStickySessionEnabled, string $cookieName): string
    {
        $usesCookie = (int) $replicas > 1 && $isStickySessionEnabled && $strategy !== LoadBalancerStrategy::ClientIp;

        return $usesCookie ? $cookieName : (string) $application->sticky_session_cookie_name;
    }

    /**
     * @return array{0: string, 1: string}|null The error toast (title, reason), or null when saved.
     */
    public function handle(Application $application, int $replicas, LoadBalancerStrategy $strategy, bool $isStickySessionEnabled, string $cookieName, ?int $maxAge): ?array
    {
        $reason = $application->replicasUnavailableReason();
        if ($reason && $replicas > 1) {
            return ['Failed to save replicas.', $reason];
        }
        if ($strategy !== $application->load_balancer_strategy && ($reason = $application->loadBalancer()->strategyUnavailableReason($strategy))) {
            return ['Failed to save the load balancer.', $reason];
        }

        $application->update([
            'replicas' => $replicas,
            'load_balancer_strategy' => $strategy,
            'is_sticky_session_enabled' => $isStickySessionEnabled,
            // The model generates a random name for an empty one.
            'sticky_session_cookie_name' => trim($cookieName),
            'sticky_session_max_age' => $maxAge,
        ]);
        if ($application->settings->is_container_label_readonly_enabled) {
            $application->update(['custom_labels' => base64_encode(implode("\n", generateLabelsApplication($application)))]);
        }

        return null;
    }

    /**
     * The view data of the Scaling form (scaling.blade.php).
     *
     * @return array<string, mixed>
     */
    public static function viewData(Application $application, string $stickySessionMaxAge): array
    {
        $loadBalancer = $application->loadBalancer();
        $durations = self::STICKY_SESSION_DURATIONS;
        if (! array_key_exists($stickySessionMaxAge, $durations)) {
            $durations[$stickySessionMaxAge] = "{$stickySessionMaxAge} seconds";
        }

        return [
            'unavailableReason' => $application->replicasUnavailableReason(),
            'loadBalancerUnavailableReason' => $loadBalancer->unavailableReason(),
            'strategies' => collect(LoadBalancerStrategy::cases())->map(function (LoadBalancerStrategy $strategy) use ($application, $loadBalancer): array {
                $reason = $loadBalancer->strategyUnavailableReason($strategy);

                return [
                    'value' => $strategy->value,
                    'label' => $strategy->label(),
                    'description' => $reason ?? $strategy->description(),
                    'disabled' => $reason !== null && $strategy !== $application->load_balancer_strategy,
                ];
            })->all(),
            'stickySessionDurations' => collect($durations)->map(fn (string $label, string|int $value): array => ['value' => (string) $value, 'label' => $label])->values()->all(),
            'supportsStickySessionMaxAge' => $loadBalancer->supportsStickySessionMaxAge(),
        ];
    }
}
