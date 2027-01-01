<?php

namespace App\Http\Controllers\Web\Resource\Sections\Concerns;

use App\Http\Controllers\Web\Resource\ClusterResourceLayout;
use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\NodeWorkload;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;

/**
 * The endpoints of a section of cluster applications and cluster databases that change the workload, like the save
 * methods of Livewire Project\ClusterApplication\Show. The class is a Controller and a ResourceSection.
 */
trait UpdatesClusterWorkload
{
    use ToastsHandledErrors;

    /**
     * The workload of the route, when the user may update it and it has the page of this section.
     */
    protected function workloadToUpdate(Request $request): NodeWorkload
    {
        $resolved = ConfigurationResource::fromRequest($request);
        $this->authorize('update', $resolved->resource);
        ClusterResourceLayout::abortUnlessPageExists($resolved, $request, self::routeNames()[0]);

        return $resolved->resource;
    }

    /**
     * Runs a save. A validation error of the action answers 422 under the field of the form ($fields maps the keys of
     * the action to them, and $fallback shows any other key). Another error is an error toast, like handleError().
     *
     * @param  callable(): string  $save  Returns the text of the success toast.
     * @param  array<string, string>  $fields
     */
    protected function save(callable $save, array $fields = [], ?string $fallback = null): JsonResponse
    {
        try {
            return SectionResponse::success($save());
        } catch (ValidationException $exception) {
            $errors = [];
            foreach ($exception->errors() as $key => $messages) {
                $errors[$fields[$key] ?? $fallback ?? $key] ??= $messages;
            }

            throw ValidationException::withMessages($errors);
        } catch (HttpExceptionInterface $exception) {
            throw $exception;
        } catch (\Throwable $exception) {
            return SectionResponse::error($this->handledErrorMessage($exception));
        }
    }

    /**
     * Like save(), for a setting that saves when the user selects it: Livewire shows its validation error as a toast.
     *
     * @param  callable(): string  $save
     */
    protected function saveSetting(callable $save): JsonResponse
    {
        try {
            return $this->save($save);
        } catch (ValidationException $exception) {
            return SectionResponse::toasts([['error', 'Error', e($exception->getMessage())]], ['failed' => true]);
        }
    }

    private static function url(Request $request, string $name): string
    {
        return route("project.cluster-application.{$name}", $request->route()->parameters(), absolute: false);
    }
}
