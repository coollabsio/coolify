<?php

namespace App\Queue;

use App\Actions\Database\StartDatabaseProxy;
use App\Jobs\CheckTransferFinishStepsJob;
use App\Jobs\CloseServerDataDirectoryJob;
use App\Jobs\DockerCleanupJob;
use App\Jobs\GithubAppPermissionJob;
use App\Jobs\RemoveContainerJob;
use App\Jobs\RestartProxyJob;
use App\Jobs\ServerConnectionCheckJob;
use App\Notifications\Internal\GeneralNotification;
use App\Notifications\Server\ForceDisabled;
use BackedEnum;
use Illuminate\Contracts\Queue\Job;
use Illuminate\Database\Eloquent\Model;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Foundation\Bus\PendingDispatch;
use Illuminate\Notifications\Notification;
use Illuminate\Queue\Attributes\DeleteWhenMissingModels;
use Illuminate\Support\Facades\Crypt;
use InvalidArgumentException;
use Lorisleiva\Actions\Decorators\JobDecorator;
use ReflectionClass;
use ReflectionMethod;
use ReflectionNamedType;
use ReflectionParameter;
use ReflectionUnionType;

/**
 * Dispatches a job that the Go backend queued (backend/internal/handoff).
 *
 * Go writes `App\Queue\GoHandoff@handle` with JSON data, so it never writes serialized PHP. This class calls
 * `dispatch()` like the PHP controller does, so the job class keeps its own queue, tries, timeout, and unique lock.
 * A notification goes to its `notifiable` argument, for example a team.
 */
final class GoHandoff
{
    /**
     * Jobs, actions, events, and notifications that a Go route or job starts. Every job with a Go handler is also
     * here, because PHP runs it when the Go worker cannot. Add one line for each new class.
     *
     * @var list<class-string>
     */
    public const ALLOWED = [
        StartDatabaseProxy::class,
        CheckTransferFinishStepsJob::class,
        CloseServerDataDirectoryJob::class,
        DockerCleanupJob::class,
        GithubAppPermissionJob::class,
        RemoveContainerJob::class,
        RestartProxyJob::class,
        ServerConnectionCheckJob::class,
        GeneralNotification::class,
        ForceDisabled::class,
    ];

    /**
     * @param  array{class: string, args: string, queue?: string, delay?: int}  $data
     */
    public function handle(Job $job, array $data): void
    {
        $class = $data['class'];
        if (! in_array($class, self::ALLOWED, true)) {
            throw new InvalidArgumentException("Go cannot dispatch [{$class}].");
        }

        try {
            $arguments = $this->arguments($class, json_decode(Crypt::decryptString($data['args']), true, flags: JSON_THROW_ON_ERROR));
        } catch (ModelNotFoundException $e) {
            // The model is gone before the job runs. SerializesModels deletes or fails the job for the same reason.
            $this->deletesWhenModelsAreMissing($class) ? $job->delete() : $job->fail($e);

            return;
        }

        if (is_subclass_of($class, Notification::class)) {
            array_shift($arguments)->notify(new $class(...$arguments));
            $job->delete();

            return;
        }

        $pending = $class::dispatch(...$arguments);
        if ($pending instanceof PendingDispatch) {
            if (isset($data['queue'])) {
                $pending->onQueue($data['queue']);
            }
            if (isset($data['delay'])) {
                $pending->delay($data['delay']);
            }
        }
        // The destructor of PendingDispatch queues the job. Delete this one only after that.
        unset($pending);

        $job->delete();
    }

    /**
     * Put the named arguments in the order of the signature. A skipped argument gets its default only when a later
     * one is present, so an action receives the same parameters as from a positional PHP call.
     *
     * @param  class-string  $class
     * @param  array<string, mixed>  $named
     * @return list<mixed>
     */
    private function arguments(string $class, array $named): array
    {
        $arguments = [];
        $defaults = [];
        if (is_subclass_of($class, Notification::class)) {
            $arguments[] = $this->model(...($named['notifiable'] ?? throw new InvalidArgumentException("Missing notifiable for [{$class}].")));
            unset($named['notifiable']);
        }
        foreach ($this->parameters($class) as $parameter) {
            $name = $parameter->getName();
            if (array_key_exists($name, $named)) {
                array_push($arguments, ...$defaults);
                $arguments[] = $this->value($parameter, $named[$name]);
                $defaults = [];
                unset($named[$name]);

                continue;
            }
            if (! $parameter->isDefaultValueAvailable()) {
                throw new InvalidArgumentException("Missing argument [{$name}] for [{$class}].");
            }
            $defaults[] = $parameter->getDefaultValue();
        }
        if ($named !== []) {
            throw new InvalidArgumentException('Unknown arguments ['.implode(', ', array_keys($named))."] for [{$class}].");
        }

        return $arguments;
    }

    /**
     * @param  class-string  $class
     * @return list<ReflectionParameter>
     */
    private function parameters(string $class): array
    {
        // An action gets the parameters of asJob() or handle(). Jobs and events get the ones of the constructor.
        if (! method_exists($class, 'makeJob')) {
            return (new ReflectionClass($class))->getConstructor()?->getParameters() ?? [];
        }
        $parameters = (new ReflectionMethod($class, method_exists($class, 'asJob') ? 'asJob' : 'handle'))->getParameters();
        if (isset($parameters[0]) && collect($this->types($parameters[0]))->contains(fn (string $type) => is_a($type, JobDecorator::class, true))) {
            array_shift($parameters);
        }

        return $parameters;
    }

    private function value(ReflectionParameter $parameter, mixed $value): mixed
    {
        if (is_array($value) && count($value) === 2 && isset($value['model'], $value['id'])) {
            return $this->model($value['model'], $value['id']);
        }
        if (is_string($value) || is_int($value)) {
            foreach ($this->types($parameter) as $type) {
                if (is_subclass_of($type, BackedEnum::class)) {
                    return $type::from($value);
                }
            }
        }

        return $value;
    }

    private function model(string $model, int $id): Model
    {
        $class = 'App\\Models\\'.$model;
        if (preg_match('/^[A-Za-z]+$/', $model) !== 1 || ! is_subclass_of($class, Model::class)) {
            throw new InvalidArgumentException("Unknown model [{$model}].");
        }

        // The query that SerializesModels uses. It also finds a soft-deleted model.
        return (new $class)->newQueryForRestoration($id)->useWritePdo()->firstOrFail();
    }

    /**
     * @return list<string>
     */
    private function types(ReflectionParameter $parameter): array
    {
        $type = $parameter->getType();
        $types = $type instanceof ReflectionUnionType ? $type->getTypes() : [$type];

        return array_values(array_map(fn (ReflectionNamedType $type) => $type->getName(), array_filter($types, fn ($type) => $type instanceof ReflectionNamedType)));
    }

    /**
     * @param  class-string  $class
     */
    private function deletesWhenModelsAreMissing(string $class): bool
    {
        $reflection = new ReflectionClass($class);

        return $reflection->getDefaultProperties()['deleteWhenMissingModels']
            ?? $reflection->getAttributes(DeleteWhenMissingModels::class) !== [];
    }
}
