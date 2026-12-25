<?php

/**
 * Router of the PHP comparison server (php -S). It runs the real HTTP kernel in the production environment, with public and
 * storage directories of the test, so that it writes no file into the worktree.
 */
use App\Rules\SafeWebhookUrl;
use GuzzleHttp\Client;
use GuzzleHttp\HandlerStack;
use GuzzleHttp\Middleware;
use GuzzleHttp\Psr7\Uri;
use Illuminate\Contracts\Http\Kernel;
use Illuminate\Http\Request;
use Laravel\Socialite\Facades\Socialite;
use Psr\Http\Message\RequestInterface;
use Psr\Http\Message\ResponseInterface;
use Stripe\Stripe;
use Stripe\StripeClient;
use Tests\Support\LaravelGoStubs\OutsideWorld;

define('LARAVEL_START', microtime(true));
require __DIR__.'/../../../vendor/autoload.php';
$app = require __DIR__.'/../../../bootstrap/app.php';
$app->usePublicPath(getenv('LARAVEL_GO_WEB_DIR').'/public');
$app->useStoragePath(getenv('LARAVEL_GO_WEB_DIR').'/storage');
$kernel = $app->make(Kernel::class);
$kernel->bootstrap();
// Socialite has its own HTTP client.
$handler = HandlerStack::create();
$handler->push(Middleware::mapRequest(fn (RequestInterface $request): RequestInterface => $request
    ->withHeader('X-Fixture-Url', (string) $request->getUri())->withUri(new Uri(getenv('LARAVEL_GO_WEB_WORLD_URL').'/'))));
$handler->push(Middleware::mapResponse(fn (ResponseInterface $response): ResponseInterface => $response->hasHeader('X-Fixture-Error')
    ? throw new RuntimeException('The provider is down.') : $response));
Socialite::swap(new class(Socialite::getFacadeRoot(), new Client(['handler' => $handler]))
{
    public function __construct(private object $manager, private Client $client) {}

    public function __call(string $method, array $arguments): object
    {
        return $this->manager->$method(...$arguments)->setHttpClient($this->client);
    }
});
// The Stripe SDK has its own HTTP client, which reaches the stub through http_proxy.
Stripe::$apiBase = 'http://api.stripe.com';
$app->bind(StripeClient::class, fn (): StripeClient => new StripeClient(['api_key' => config('subscription.stripe_api_key'), 'api_base' => 'http://api.stripe.com']));
// Servers and providers are stubs. The names resolve as in tests/TestCase.php.
OutsideWorld::attach(getenv('LARAVEL_GO_WEB_WORLD'), getenv('LARAVEL_GO_WEB_WORLD_URL'))->usePhp();
SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => match (true) {
    $host === 'localhost' => ['127.0.0.1', '::1'],
    preg_match('/\.(invalid|test|example)$/', $host) === 1 => [],
    default => ['93.184.216.34'],
});
$response = $kernel->handle($request = Request::capture())->send();
$kernel->terminate($request, $response);
