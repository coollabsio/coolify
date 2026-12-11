<?php

use App\Http\Controllers\Api\ServiceApplicationsController;
use App\Http\Controllers\Webhook\Concerns\MatchesManualWebhookApplications;
use App\Http\Middleware\ApiAllowed;
use App\Models\Service;
use App\Models\ServiceApplication;
use Illuminate\Foundation\Testing\RefreshDatabase;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\RateLimiter;
use Illuminate\Support\Facades\Route;

uses(RefreshDatabase::class);

it('applies only the IP allow-list, not the REST API switch, to MCP and MCP switch routes', function () {
    $mcp = Route::getRoutes()->match(Request::create('/mcp', 'POST'));
    $enable = Route::getRoutes()->match(Request::create('/api/v1/mcp/enable', 'POST'));
    $disable = Route::getRoutes()->match(Request::create('/api/v1/mcp/disable', 'POST'));

    expect($mcp)->not->toBeNull()
        ->and($mcp->gatherMiddleware())->not->toContain(ApiAllowed::class)
        ->and($enable->gatherMiddleware())->not->toContain(ApiAllowed::class)
        ->and($disable->gatherMiddleware())->not->toContain(ApiAllowed::class)
        ->and($mcp->gatherMiddleware())->toContain('api.ip.allowed')
        ->and($enable->gatherMiddleware())->toContain('api.ip.allowed')
        ->and($disable->gatherMiddleware())->toContain('api.ip.allowed');
});

it('counts failed manual webhook secrets only when no application authorized the delivery', function () {
    $helper = new class
    {
        use MatchesManualWebhookApplications;

        public function reply(array $payloads): int
        {
            return $this->manualWebhookResponse(collect($payloads), $this->manualWebhookTokenAttempt('wrong-token'))->getStatusCode();
        }

        public function failed(string $key): array
        {
            return $this->failedManualWebhookPayload($key);
        }
    };
    $failureKey = 'manual-webhook-failures:gitlab:192.0.2.44:app';

    expect($helper->reply([['status' => 'success', 'message' => 'queued'], $helper->failed($failureKey)]))->toBe(200);
    expect(RateLimiter::attempts($failureKey))->toBe(0);

    expect($helper->reply([$helper->failed($failureKey)]))->toBe(200);
    expect(RateLimiter::attempts($failureKey))->toBe(1);
});

it('does not reveal how many applications share a manual webhook repository', function () {
    $helper = new class
    {
        use MatchesManualWebhookApplications;

        public function reply(array $payloads): string
        {
            return $this->manualWebhookResponse(collect($payloads), $this->manualWebhookTokenAttempt('wrong-token'))->getContent();
        }

        public function failed(): array
        {
            return $this->failedManualWebhookPayload(null);
        }
    };
    $failure = $helper->failed();

    expect($helper->reply([$failure, $failure]))->toBe($helper->reply([$failure]));
    expect($helper->reply([$failure, ['status' => 'success', 'message' => 'queued']]))
        ->not->toContain('No matching application or invalid signature.');
});

it('does not include nested service and server details in a service application response', function () {
    $application = new ServiceApplication;
    $application->forceFill(['name' => 'app']);
    $application->setRelation('service', (new Service)->forceFill(['name' => 'service']));
    $method = new ReflectionMethod(ServiceApplicationsController::class, 'removeSensitiveData');

    $result = $method->invoke(new ServiceApplicationsController, $application);

    expect($result)->not->toHaveKey('service');
});
