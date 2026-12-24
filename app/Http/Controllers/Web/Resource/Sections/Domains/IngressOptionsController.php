<?php

namespace App\Http\Controllers\Web\Resource\Sections\Domains;

use App\Actions\Application\SaveApplicationCertificateResolver;
use App\Actions\Application\SaveApplicationIngressOptions;
use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Models\Application;
use App\Models\User;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Gate;
use Illuminate\Support\Facades\Route;
use Throwable;

/**
 * The Ingress options card of the application Domains page (Livewire Project\Application\IngressOptions):
 * components/resource/sections/domains/IngressOptions.svelte. DomainsSection adds its props and its routes. Each
 * endpoint saves one form of the card and answers `saved: true`, or an error toast like handleError().
 */
class IngressOptionsController extends Controller
{
    /**
     * @param  array<string, mixed>  $parameters
     * @return array<string, mixed>
     */
    public static function props(Application $application, ?User $user, array $parameters): array
    {
        $url = fn (string $name): string => route("project.application.domains.ingress.{$name}", $parameters, absolute: false);

        return [
            'canUpdate' => Gate::forUser($user)->allows('update', $application),
            'form' => SaveApplicationIngressOptions::fields($application, $user),
            ...SaveApplicationIngressOptions::viewData($application),
            'urls' => [
                'basicAuth' => $url('basic-auth'),
                'ipAllowlist' => $url('ip-allowlist'),
                'proxyOptions' => $url('proxy-options'),
                'certificateResolver' => $url('certificate-resolver'),
            ],
        ];
    }

    public static function routes(): void
    {
        Route::post('/domains/ingress/basic-auth', [self::class, 'saveBasicAuth'])->name('project.application.domains.ingress.basic-auth');
        Route::post('/domains/ingress/ip-allowlist', [self::class, 'saveIpAllowlist'])->name('project.application.domains.ingress.ip-allowlist');
        Route::post('/domains/ingress/proxy-options', [self::class, 'saveProxyOptions'])->name('project.application.domains.ingress.proxy-options');
        Route::post('/domains/ingress/certificate-resolver', [self::class, 'saveCertificateResolver'])->name('project.application.domains.ingress.certificate-resolver');
    }

    /**
     * Livewire saveBasicAuth(). The client sends the password as `password`, which TrimStrings leaves as typed.
     */
    public function saveBasicAuth(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $input = [
            ...$request->only(SaveApplicationIngressOptions::BASIC_AUTH_FIELDS),
            'httpBasicAuthPassword' => $request->input('password'),
        ];

        return $this->attempt(function () use ($application, $input): void {
            $values = $this->validated($application, SaveApplicationIngressOptions::BASIC_AUTH_FIELDS, $input);
            app(SaveApplicationIngressOptions::class)->saveBasicAuth($application, [
                ...$values,
                'isHttpBasicAuthEnabled' => filter_var($values['isHttpBasicAuthEnabled'], FILTER_VALIDATE_BOOLEAN),
                'httpBasicAuthUsername' => $values['httpBasicAuthUsername'] ?? null,
                'httpBasicAuthPassword' => $values['httpBasicAuthPassword'] ?? null,
            ]);
        });
    }

    /**
     * Livewire saveIpAllowlist().
     */
    public function saveIpAllowlist(Request $request): JsonResponse
    {
        $application = $this->application($request);

        return $this->attempt(function () use ($application, $request): void {
            $values = $this->validated($application, ['ipAllowlist'], ['ipAllowlist' => $request->input('ipAllowlist')]);
            app(SaveApplicationIngressOptions::class)->saveIpAllowlist($application, $values['ipAllowlist'] ?? null);
        });
    }

    /**
     * Livewire saveProxyOptions().
     */
    public function saveProxyOptions(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $request->validate(['isGzipEnabled' => ['required', 'boolean'], 'isStripprefixEnabled' => ['required', 'boolean']]);

        return $this->attempt(fn () => app(SaveApplicationIngressOptions::class)
            ->saveProxyOptions($application, $request->boolean('isGzipEnabled'), $request->boolean('isStripprefixEnabled')));
    }

    /**
     * Livewire saveCertificateResolver(). Validation errors show under the field (422).
     */
    public function saveCertificateResolver(Request $request): JsonResponse
    {
        $application = $this->application($request);
        $values = validator(
            $request->only(['certificateResolverMode', 'certificateResolverName']),
            SaveApplicationCertificateResolver::rules(),
            SaveApplicationCertificateResolver::messages(),
            SaveApplicationCertificateResolver::attributes(),
        )->validate();

        return $this->attempt(
            fn () => SaveApplicationCertificateResolver::run($application, $values['certificateResolverMode'], $values['certificateResolverName'] ?? null),
            'Certificate resolver saved.',
        );
    }

    private function application(Request $request): Application
    {
        $application = ConfigurationResource::fromRequest($request)->resource;
        abort_unless($application instanceof Application, 404);
        $this->authorize('update', $application);

        return $application;
    }

    /**
     * @param  list<string>  $fields
     * @param  array<string, mixed>  $input
     * @return array<string, mixed>
     */
    private function validated(Application $application, array $fields, array $input): array
    {
        return validator($input, SaveApplicationIngressOptions::rules($application, $fields), SaveApplicationIngressOptions::messages())->validate();
    }

    /**
     * Livewire shows every error of these saves, also a validation error, as an error toast (handleError()).
     */
    private function attempt(callable $save, string $message = 'Settings saved.'): JsonResponse
    {
        try {
            $save();
        } catch (Throwable $e) {
            return SectionResponse::error(e($e->getMessage()));
        }

        return SectionResponse::toasts([['success', 'Success', $message]], ['saved' => true]);
    }
}
