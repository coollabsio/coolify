<?php

namespace Tests\Support\LaravelGoStubs;

use GuzzleHttp\Exception\ConnectException;
use GuzzleHttp\Promise\Create;
use GuzzleHttp\Psr7\Uri;
use Illuminate\Filesystem\Filesystem;
use Illuminate\Support\Facades\Http;
use Illuminate\Support\Facades\Storage;
use Psr\Http\Message\RequestInterface;
use Psr\Http\Message\ResponseInterface;
use RuntimeException;
use Symfony\Component\Process\Process as SymfonyProcess;

/**
 * Fake servers and fake providers for a PHP and a Go run of the same case. Both runs use the same stub ssh and
 * scp and the same local HTTP server, so their transcripts can be compared with toBe().
 *
 * A rule is `['match' => 'text', ...reply]`. The first rule whose text is in the call wins. `sequence` has a list
 * of replies, and the last one repeats.
 *
 * SSH reply: stdout, stderr, exit_code, delay_ms, file (content of an scp download), host_key (of a scan, null for
 * none). The text is the script or the command with its stdin. "host key scan", "mux open", "mux check" and
 * "mux health" match the calls that Coolify makes itself. `host` limits a rule to one address. Without a match the
 * command succeeds without output.
 *
 * HTTP reply: status, headers, body (text, or an array that is sent as JSON), delay_ms, and error ("connect" or
 * "timeout"). The text is "METHOD https://host/path?query" and the body. Without a match the reply is a 404, and the
 * transcript entry has `unmatched`.
 */
final class OutsideWorld
{
    /** @var array<string, string|false> */
    private array $environment = [];

    private ?string $previousStoragePath = null;

    private ?object $redirectedHttp = null;

    private ?SymfonyProcess $smtp = null;

    private function __construct(
        public readonly string $directory,
        private readonly SymfonyProcess $server,
        public readonly string $url,
        private readonly bool $mux,
    ) {}

    /**
     * @param  list<array<string, mixed>>  $ssh
     * @param  list<array<string, mixed>>  $http
     * @param  bool  $mux  Use multiplexed SSH connections, as production does. The transcript then has the calls that
     *                     check, open and stop the master.
     */
    public static function start(array $ssh = [], array $http = [], bool $mux = false): self
    {
        // The SSH guard of tests/TestCase.php accepts only a stub in this directory.
        $directory = sys_get_temp_dir().'/outside-world-'.bin2hex(random_bytes(6));
        mkdir($directory, 0700);
        foreach (['ssh', 'scp'] as $program) {
            copy(__DIR__.'/fake-ssh.php', "$directory/$program");
            chmod("$directory/$program", 0700);
        }
        copy(__DIR__.'/fake-sftp.php', "$directory/fake-sftp.php");
        file_put_contents("$directory/timeout", "#!/bin/sh\nFAKE_SSH_TIMEOUT=\$1 PATH=\"$directory:\$PATH\"\nexport FAKE_SSH_TIMEOUT PATH\nshift\nexec \"\$@\"\n");
        chmod("$directory/timeout", 0700);

        $socket = stream_socket_server('tcp://127.0.0.1:0');
        $address = stream_socket_get_name($socket, false);
        fclose($socket);
        $server = new SymfonyProcess([PHP_BINARY, '-n', '-S', $address, __DIR__.'/http-router.php'], $directory, ['OUTSIDE_WORLD_DIRECTORY' => $directory], timeout: null);
        $server->disableOutput()->start();

        $world = new self($directory, $server, "http://$address", $mux);
        $world->rules($ssh, $http);
        $deadline = microtime(true) + 5;
        while (@file_get_contents("http://$address/__ready") !== 'ready') {
            if (! $server->isRunning() || microtime(true) > $deadline) {
                $world->stop();

                throw new RuntimeException('The fixture HTTP server did not start.');
            }
            usleep(20_000);
        }

        return $world;
    }

    /**
     * The world of another process, for a PHP server that a test starts. Only usePhp() works on it.
     */
    public static function attach(string $directory, string $url): self
    {
        return new self($directory, new SymfonyProcess(['false']), $url, false);
    }

    /**
     * Replace the rules and start again with empty transcripts.
     *
     * @param  list<array<string, mixed>>  $ssh
     * @param  list<array<string, mixed>>  $http
     */
    public function rules(array $ssh, array $http): void
    {
        foreach (['ssh' => $ssh, 'http' => $http] as $name => $rules) {
            file_put_contents("$this->directory/$name-rules.json", json_encode($rules, JSON_THROW_ON_ERROR));
        }
        $this->reset();
    }

    /**
     * Start the next run: empty transcripts, sequences from the first reply, no SSH files, and no open master.
     */
    public function reset(): void
    {
        $files = new Filesystem;
        $files->delete([...glob("$this->directory/*.jsonl"), ...glob("$this->directory/*-state.json"), ...glob("$this->directory/master-*")]);
        $files->deleteDirectory("$this->directory/storage");
        foreach (['app/ssh/keys', 'app/ssh/mux', 'app/ssh/known_hosts', 'framework/cache/data', 'framework/views', 'logs'] as $path) {
            mkdir("$this->directory/storage/$path", 0700, true);
        }
    }

    /**
     * Send the SSH commands and the HTTP requests of this PHP process to the stubs. Clients that do not use the Http
     * facade (the AWS SDK of S3Storage) reach the server through HTTP_PROXY, so their URLs must start with http://.
     */
    public function usePhp(): void
    {
        $this->setEnvironment([
            'PATH' => $this->directory.':'.getenv('PATH'),
            'HTTP_PROXY' => $this->url,
            'NO_PROXY' => '127.0.0.1,localhost',
        ]);
        $this->previousStoragePath ??= storage_path();
        app()->useStoragePath("$this->directory/storage");
        config([
            'constants.ssh.mux_enabled' => $this->mux,
            'constants.ssh.retry_base_delay' => 0,
            'filesystems.disks.ssh-keys.root' => "$this->directory/storage/app/ssh/keys",
            'filesystems.disks.ssh-mux.root' => "$this->directory/storage/app/ssh/mux",
        ]);
        Storage::forgetDisk(['ssh-keys', 'ssh-mux']);

        $http = Http::getFacadeRoot();
        if ($this->redirectedHttp === $http) {
            return;
        }
        $this->redirectedHttp = $http;
        Http::allowStrayRequests([$this->url, "$this->url/*"]);
        // The last global middleware is next to the handler, so a request that the application repeats is recorded again.
        Http::globalMiddleware(fn (callable $handler) => function (RequestInterface $request, array $options) use ($handler) {
            $original = $request->getUri();
            $server = new Uri($this->url);
            $request = $request
                ->withUri($original->withScheme('http')->withHost($server->getHost())->withPort($server->getPort())->withUserInfo(''))
                ->withHeader('X-Fixture-Url', (string) $original);

            return Create::promiseFor($handler($request, $options))->then(function (ResponseInterface $response) use ($request, $original, $options) {
                $error = $response->getHeaderLine('X-Fixture-Error');
                if ($error === '') {
                    return $response;
                }
                $origin = $original->getScheme().'://'.$original->getHost().($original->getPort() ? ':'.$original->getPort() : '');
                $port = $original->getPort() ?? ($original->getScheme() === 'https' ? 443 : 80);
                throw $error === 'timeout'
                    ? new ConnectException('cURL error 28: Operation timed out after '.(int) (($options['timeout'] ?? 30) * 1000)." milliseconds for $origin", $request->withUri($original), null, ['errno' => CURLE_OPERATION_TIMEDOUT, 'request_size' => 1])
                    : new ConnectException("cURL error 7: Failed to connect to {$original->getHost()} port $port: Connection refused for $origin", $request->withUri($original), null, ['errno' => CURLE_COULDNT_CONNECT]);
            });
        });
    }

    /**
     * The environment for the Go process. It sends the ssh, scp and HTTP calls of Go to the stubs.
     *
     * @return array<string, string>
     */
    public function goEnvironment(): array
    {
        return [
            'APP_ENV' => 'testing',
            'PATH' => $this->directory.':'.getenv('PATH'),
            'COOLIFY_STORAGE_PATH' => "$this->directory/storage",
            'COOLIFY_OUTBOUND_FIXTURE' => $this->url,
            'HTTP_PROXY' => '',
            'MUX_ENABLED' => $this->mux ? 'true' : 'false',
            'SSH_RETRY_BASE_DELAY' => '0',
            'SSH_MAX_RETRIES' => (string) config('constants.ssh.max_retries'),
            'SSH_HANDSHAKE_MAX_RETRIES' => (string) config('constants.ssh.handshake_max_retries'),
            'SSH_COMMAND_TIMEOUT' => (string) config('constants.ssh.command_timeout'),
            'SSH_HOST_KEY_CHECKING' => (string) config('constants.ssh.host_key_checking'),
        ];
    }

    /**
     * The calls since the last reset, in order. Paths of the SSH directory are written as <ssh>/.
     *
     * @param  array<string, string>  $replace  Text to replace, for example a random uuid => "<server>"
     * @return array{ssh: list<array<string, mixed>>, http: list<array<string, mixed>>}
     */
    public function transcript(array $replace = []): array
    {
        $read = fn (string $name): array => array_map(
            fn (string $line): array => json_decode($replace === [] ? $line : strtr($line, $replace), true, flags: JSON_THROW_ON_ERROR),
            is_file("$this->directory/$name.jsonl") ? file("$this->directory/$name.jsonl", FILE_IGNORE_NEW_LINES) : [],
        );

        return ['ssh' => $read('ssh'), 'http' => $read('http')];
    }

    /**
     * The rules that a call reached since the last rules() or reset(), or the ones that no call reached. A rule for an
     * answer that is not always read has 'optional' => true.
     *
     * @return list<string>
     */
    public function replies(bool $reached): array
    {
        $replies = [];
        foreach (['ssh', 'http'] as $name) {
            $state = json_decode((string) @file_get_contents("$this->directory/$name-state.json"), true) ?: [];
            foreach (json_decode((string) file_get_contents("$this->directory/$name-rules.json"), true) as $index => $rule) {
                if (isset($state[$index]) === $reached && ! ($rule['optional'] ?? false)) {
                    $replies[] = "$name: {$rule['match']}";
                }
            }
        }

        return $replies;
    }

    /**
     * Start a mail server on a loopback port.
     *
     * @param  string  $mode  see smtp-server.php
     */
    public function smtp(string $mode): int
    {
        $port = "$this->directory/smtp-port";
        $this->smtp = new SymfonyProcess([PHP_BINARY, __DIR__.'/smtp-server.php', $port, "$this->directory/smtp.jsonl", $mode], timeout: null);
        $this->smtp->start();
        for ($i = 0; $i < 250 && ! is_file($port); $i++) {
            usleep(20_000);
        }

        return (int) file_get_contents($port);
    }

    /** @return list<array<string, mixed>> the emails that the mail server received */
    public function emails(): array
    {
        $file = "$this->directory/smtp.jsonl";

        return is_file($file) ? array_map(fn (string $line): array => json_decode($line, true), file($file)) : [];
    }

    /**
     * Stop the server and restore the environment. Call it in afterEach() or finally.
     */
    public function stop(): void
    {
        $this->server->stop(1);
        $this->smtp?->stop(1);
        foreach ($this->environment as $name => $value) {
            $value === false ? putenv($name) : putenv("$name=$value");
            if ($value === false) {
                unset($_ENV[$name], $_SERVER[$name]);
            } else {
                $_ENV[$name] = $_SERVER[$name] = $value;
            }
        }
        $this->environment = [];
        if ($this->previousStoragePath !== null) {
            app()->useStoragePath($this->previousStoragePath);
        }
        (new Filesystem)->deleteDirectory($this->directory);
    }

    /**
     * @param  array<string, string>  $values
     */
    private function setEnvironment(array $values): void
    {
        foreach ($values as $name => $value) {
            if (array_key_exists($name, $this->environment)) {
                continue;
            }
            $this->environment[$name] = getenv($name);
            putenv("$name=$value");
            $_ENV[$name] = $_SERVER[$name] = $value;
        }
    }
}
