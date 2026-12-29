# Outside connections

`internal/remote` runs commands on servers through SSH. `internal/outbound` sends HTTP requests to providers and S3 storages. Both behave as the PHP helpers do. In a live job, use `d.Remote` and `d.HTTP`.

## Servers

```go
server, err := remote.LoadServer(ctx, db, id) // remote.ErrServerNotFound when it is gone or in the trash
out, err := runner.Run(ctx, server, []string{"docker ps", "cat " + remote.Quote(path)}, remote.Opts{})
```

| Go | PHP |
| --- | --- |
| `Run` | `instant_remote_process()`. `Opts.Short` is `instant_remote_process_with_timeout()` |
| `WriteFile` | `instant_remote_write_file()` |
| `Upload`, `Download` | `instant_scp()`, `instant_scp_from_server()` |
| `Stream` with `DeploymentLine` | One command of `execute_remote_command()`, with live output |
| `Retry` | `SshRetryHandler`, for a caller that runs its own process |
| `Probe`, `LearnHostKey`, `StopMaster` | The methods of `SshMultiplexingHelper` |
| `Redact` | `SensitiveDataRedactor::redactText()` |

- The caller checks that the server belongs to the team. `LoadServer` does not.
- The runner refuses a disabled server, which includes a transferred one. Before you call a cloud or DNS provider for a server, call `server.AssertNotTransferredAway()`.
- Quote each value in a command with `remote.Quote`. For a non-root user, the runner adds sudo.
- `Output.Null` is true when PHP returns `null`: the command printed `null`, or it failed with `Opts.IgnoreErrors`. As in PHP, a command that prints only `0` gives an empty text.
- `Error` has the text and the exit code of the PHP exception. A timeout has code 124.
- `Stream` does not try again and does not redact its output. Call `Redact` before you save it.

### Shared SSH connections

Go and PHP use the same master connections in `/var/www/html/storage/app/ssh/mux`. This is safe only when both take the same lock before they open or replace a master, so `remote.Options.Cache` decides:

- `RedisCache` takes the lock `ssh_mux_lock_<host>_<uuid>` of PHP. `Values` is the Redis cache connection and `Locks` is the default Redis connection. `Prefix` is `REDIS_PREFIX` followed by `CACHE_PREFIX`.
- Without a cache, each command opens its own connection.

Before a command uses a master, the runner checks it with two short `ssh` processes, as PHP does. Unlike PHP, it then uses the same socket file for 10 seconds without a new check. After a failed command, or when the socket file is gone or another one, it checks again.

`MemoryCache` is for unit tests. It cannot coordinate with PHP, so do not use it in a process that runs next to PHP.

## Providers

```go
response, err := client.Do(ctx, outbound.Request{Method: "GET", URL: url, Token: token, Rule: &outbound.Rule{},
	Retry: outbound.Retry{Times: 3, Delay: outbound.Backoff(100 * time.Millisecond)}})
if err == nil {
	err = response.Err() // *outbound.StatusError for status 400 and higher
}
```

- Set `Rule` for each URL that a user can change. It is `SafeWebhookUrl`: it checks the host when the request starts, and the connection goes only to the checked addresses. Use `client.GitSource()` and `client.SMTPHost()` for these two variants. `client.Validate` returns the message for a form.
- `Redirects` is `FollowRedirects` by default. Use `NoRedirects` or `SameOriginRedirects` where the PHP code does.
- The timeout is 30 seconds and the body limit is 8 MiB, with at most 500 000 JSON values. Change the time and the size with `Timeout` and `MaxBytes`.
- The text of `ConnectionError` has no path and no query. The text of `StatusError` has the start of the response body, as in PHP. Do not show it if the provider can return a secret.
- `LoadStorage`, `TestStorage` and `S3` work with S3 storages. SFTP, FTPS and WebDAV storages, multipart uploads and streamed bodies are not ported.

## Tests

`Tests\Support\LaravelGoStubs\OutsideWorld` replaces `ssh`, `scp` and all providers for a PHP run and a Go run. The docblock of the class describes the rules.

```php
$world = OutsideWorld::start(
    ssh: [['match' => 'docker ps', 'stdout' => "web\n"]],
    http: [['match' => 'GET https://api.example.com/v1/zones', 'body' => ['zones' => []]]],
);
$world->usePhp();
// Run PHP.
$php = $world->transcript();
$world->reset();
// Run Go with $world->goEnvironment().
expect($world->transcript())->toBe($php);
$world->stop(); // in finally
```

- A request without a rule gets status 404 and `unmatched` in the transcript.
- Go sends its HTTP requests to the stub only when `APP_ENV` is `testing` and `COOLIFY_OUTBOUND_FIXTURE` has a `127.0.0.1` address.
- An S3 endpoint in a test must start with `http://`, because the AWS SDK of PHP reaches the stub through a proxy.
- `scripts/test-laravel-go-remote` compares both packages with PHP. It passes its arguments to Pest.
