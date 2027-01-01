<?php

namespace App\Http\Controllers\Web\Resource\Sections;

use App\Actions\Application\SaveApplicationScaling;
use App\Enums\LoadBalancerStrategy;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Illuminate\Validation\Rule;
use Throwable;

/**
 * The Scaling page of applications (Livewire Project\Application\Scaling with Project\Shared\Destination):
 * components/resource/sections/Scaling.svelte. The replicas and load balancer form, then the servers
 * (ServersSection, which registers the server actions under /scaling).
 */
class ScalingSection extends Controller implements ResourceSection, SectionRoutes
{
    public static function routeNames(): array
    {
        return ['project.application.scaling'];
    }

    public static function component(): string
    {
        return 'Scaling';
    }

    public static function props(Model $resource, Request $request): array
    {
        /** @var Application $resource */
        return [
            'servers' => ServersSection::props($resource, $request),
            'scaling' => [
                'canUpdate' => Gate::allows('update', $resource),
                'isCompose' => $resource->build_pack === 'dockercompose',
                'replicas' => (int) $resource->replicas,
                'maxReplicas' => Application::MAX_REPLICAS,
                'hasPersistentStorages' => $resource->persistentStorages()->exists(),
                'clientIpStrategy' => LoadBalancerStrategy::ClientIp->value,
                'form' => [
                    'replicas' => (int) $resource->replicas,
                    'loadBalancerStrategy' => $resource->load_balancer_strategy->value,
                    'isStickySessionEnabled' => (bool) $resource->is_sticky_session_enabled,
                    'stickySessionCookieName' => (string) $resource->sticky_session_cookie_name,
                    'stickySessionMaxAge' => (string) $resource->sticky_session_max_age,
                ],
                'minStickySessionMaxAge' => Application::MIN_STICKY_SESSION_MAX_AGE,
                'maxStickySessionMaxAge' => Application::MAX_STICKY_SESSION_MAX_AGE,
                ...SaveApplicationScaling::viewData($resource),
                'url' => route('project.application.scaling.save', $request->route()->parameters(), absolute: false),
            ],
        ];
    }

    public static function routes(string $type): void
    {
        if ($type !== 'application') {
            return;
        }
        Route::post('/scaling', [self::class, 'save'])->name('project.application.scaling.save');
    }

    /**
     * Scaling::submit().
     */
    public function save(Request $request): JsonResponse
    {
        $application = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($application instanceof Application, 404);
        $this->authorize('update', $application);

        $request->validate([
            'loadBalancerStrategy' => ['required', Rule::enum(LoadBalancerStrategy::class)],
            'isStickySessionEnabled' => ['required', 'boolean'],
            'stickySessionCookieName' => ['nullable', 'string'],
        ]);
        $strategy = LoadBalancerStrategy::from($request->string('loadBalancerStrategy')->value());
        $isStickySessionEnabled = $request->boolean('isStickySessionEnabled');
        $input = [
            'replicas' => $request->input('replicas'),
            'stickySessionCookieName' => SaveApplicationScaling::usedCookieName($application, (int) $request->input('replicas'), $strategy, $isStickySessionEnabled, (string) $request->input('stickySessionCookieName')),
            'stickySessionMaxAge' => $request->input('stickySessionMaxAge'),
        ];
        $validated = validator($input, SaveApplicationScaling::rules(), SaveApplicationScaling::messages())->validate();

        try {
            $error = SaveApplicationScaling::run(
                $application,
                (int) $validated['replicas'],
                $strategy,
                $isStickySessionEnabled,
                $validated['stickySessionCookieName'],
                filled($validated['stickySessionMaxAge'] ?? null) ? (int) $validated['stickySessionMaxAge'] : null,
            );
        } catch (Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }
        if ($error) {
            return SectionResponse::toasts([['error', $error[0], e($error[1])]]);
        }

        return SectionResponse::toasts([['success', 'Scaling updated.', 'Redeploy to apply the change.']]);
    }
}
