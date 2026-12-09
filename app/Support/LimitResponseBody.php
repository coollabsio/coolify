<?php

namespace App\Support;

use GuzzleHttp\Promise\PromiseInterface;
use GuzzleHttp\Psr7\DroppingStream;
use GuzzleHttp\Psr7\Utils;
use Psr\Http\Message\RequestInterface;

/**
 * Guzzle middleware that limits the response body of a request to a host that a user chose.
 * Guzzle buffers the body in php://temp, which moves to a file in the temp directory and has no maximum, and cURL
 * decodes every Content-Encoding first. A response of a few hundred bytes can fill the disk that way.
 * The sink gets the decoded bytes, so the limit covers an inflated body as well as a plain large one. cURL stops the
 * transfer when the sink is full, and the request fails like a connection failure.
 */
class LimitResponseBody
{
    public const int DEFAULT_MAX_BYTES = 10 * 1024 * 1024;

    public function __construct(private int $maxBytes = self::DEFAULT_MAX_BYTES) {}

    public function __invoke(callable $handler): callable
    {
        return function (RequestInterface $request, array $options) use ($handler): PromiseInterface {
            // A retry or a redirect calls the handler again, so every request gets its own sink.
            $options['sink'] = new DroppingStream(Utils::streamFor(Utils::tryFopen('php://temp', 'w+')), $this->maxBytes);

            return $handler($request, $options);
        };
    }
}
