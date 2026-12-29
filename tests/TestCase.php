<?php

namespace Tests;

use App\Rules\SafeWebhookUrl;
use Illuminate\Container\Container;
use Illuminate\Foundation\Testing\TestCase as BaseTestCase;
use Illuminate\Http\Client\StrayRequestException;
use Illuminate\Support\Facades\Facade;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Process;
use Psr\Http\Message\RequestInterface;
use Tests\Support\FluxCommandRecorder;
use Tests\Support\NoRealSshProcessFactory;

abstract class TestCase extends BaseTestCase
{
    use CreatesApplication;

    /** @var list<string> SSH commands and HTTP requests that the guards refused, also when the code caught the error */
    private array $refusedConnections = [];

    /**
     * A test must not reach a real server. Fake SSH commands with fakeRemoteProcesses() and HTTP requests with
     * Http::fake(). An unfaked SSH command or HTTP request throws at once instead of waiting for a timeout.
     * The URL rules do not send DNS queries: a host name resolves to one public address, and the reserved names
     * of RFC 6761 (.invalid, .test, .example) do not resolve. Give the rule a resolver for other answers.
     */
    protected function setUp(): void
    {
        parent::setUp();

        Process::swap(new NoRealSshProcessFactory(function (string $command): void {
            $this->refusedConnections[] = $command;
        }));
        SafeWebhookUrl::resolveHostsUsing(fn (string $host): array => match (true) {
            $host === 'localhost' => ['127.0.0.1', '::1'],
            preg_match('/\.(invalid|test|example)$/', $host) === 1 => [],
            default => ['93.184.216.34'],
        });
        Http::preventStrayRequests();
        if (getenv('RECORD_FLUX_COMMANDS') === '1') {
            Http::globalMiddleware(fn (callable $handler) => function (RequestInterface $request, array $options) use ($handler) {
                FluxCommandRecorder::record($this, $request);

                return $handler($request, $options);
            });
        }
        Http::globalMiddleware(fn (callable $handler) => function (RequestInterface $request, array $options) use ($handler) {
            try {
                return $handler($request, $options);
            } catch (StrayRequestException $exception) {
                $this->refusedConnections[] = $request->getMethod().' '.$request->getUri();

                throw $exception;
            }
        });
    }

    /**
     * Fails a test that passed although the code under test caught a refused connection.
     */
    protected function assertPostConditions(): void
    {
        parent::assertPostConditions();

        if ($this->refusedConnections !== []) {
            $this->fail("The test tried to reach a real server, and the code caught the error. Fake the SSH commands with fakeRemoteProcesses() and the HTTP requests with Http::fake():\n".implode("\n", $this->refusedConnections));
        }
    }

    /**
     * Laravel flushes the application on tear down but leaves it set as the facade
     * application and container instance. Plain unit tests that mock facades or call
     * helpers afterwards would then resolve bindings from that empty application.
     */
    protected function tearDown(): void
    {
        parent::tearDown();

        Facade::clearResolvedInstances();
        Facade::setFacadeApplication(null);
        Container::setInstance(null);
    }
}
