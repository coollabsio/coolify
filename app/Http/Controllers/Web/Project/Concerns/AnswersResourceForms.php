<?php

namespace App\Http\Controllers\Web\Project\Concerns;

use App\Http\Controllers\Web\Source\SourceController;
use App\Models\Environment;
use App\Models\Project;
use Illuminate\Database\Eloquent\ModelNotFoundException;
use Illuminate\Database\UniqueConstraintViolationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Validator;

/**
 * The lookups and the JSON answers of the "New resource" endpoints (ResourceCreateController and
 * ClusterResourceCreateController): a 422 {toast} for an error that Livewire shows as an error toast, or a 422 {errors}
 * for the field errors of the Livewire form.
 */
trait AnswersResourceForms
{
    /**
     * The project and environment of the session team, as the submit() of the Livewire forms look them up.
     *
     * @return array{0: Project, 1: Environment}
     */
    private function projectAndEnvironment(string $project_uuid, string $environment_uuid): array
    {
        $project = Project::ownedByCurrentTeam()->where('uuid', $project_uuid)->firstOrFail();
        $environment = $project->environments()->where('uuid', $environment_uuid)->firstOrFail();

        return [$project, $environment];
    }

    /**
     * @param  array<string, mixed>  $input
     * @param  array<string, mixed>  $rules
     * @param  array<string, string>  $attributes
     * @param  array<string, mixed>  $values  Field values that the form shows with the errors.
     * @param  array<string, string>  $messages
     */
    private function fieldErrors(array $input, array $rules, array $attributes = [], array $values = [], array $messages = []): ?JsonResponse
    {
        $validator = Validator::make($input, $rules, $messages, $attributes);

        return $validator->fails() ? response()->json(['values' => (object) $values, 'errors' => $validator->errors()->toArray()], 422) : null;
    }

    /**
     * handleError() of a Livewire form: a 404 for a missing record, else the message as an error toast.
     *
     * @param  array<string, mixed>  $extra
     */
    private function errorToast(\Throwable $error, array $extra = []): JsonResponse
    {
        if ($error instanceof ModelNotFoundException) {
            abort(404);
        }

        return $this->toast($this->errorMessage($error), $extra);
    }

    private function errorMessage(\Throwable $error): string
    {
        return match (true) {
            $error instanceof UniqueConstraintViolationException => 'Duplicate entry found. Please use a different name.',
            default => $error->getMessage(),
        };
    }

    /**
     * @param  array<string, mixed>  $extra
     */
    private function toast(string $message, array $extra = []): JsonResponse
    {
        return response()->json([...$extra, 'toast' => $this->toastBody($message)], 422);
    }

    /**
     * @return array{type: string, title: string, description: string}
     */
    private function toastBody(string $message): array
    {
        return ['type' => 'error', 'title' => 'Error', 'description' => e($message)];
    }

    private function queryString(Request $request, string $key): ?string
    {
        $value = $request->query($key);

        return is_string($value) ? $value : null;
    }

    private function stringInput(Request $request, string $key): string
    {
        $value = $request->input($key);

        return is_string($value) ? $value : '';
    }

    private function nullableString(Request $request, string $key): ?string
    {
        $value = $request->input($key);

        return is_string($value) ? $value : null;
    }

    /**
     * A text of the JSON body as the user typed it: TrimStrings and ConvertEmptyStringsToNull change $request->input(), but
     * skip Livewire requests.
     */
    private function rawInput(Request $request, string $key): string
    {
        $value = data_get(json_decode($request->getContent(), true), $key);

        return is_string($value) ? $value : '';
    }

    /**
     * The "+ Add … App" modal of the private repository forms, which embeds livewire:source.{github,gitlab,gitea}.create.
     *
     * @param  'github'|'gitlab'|'gitea'  $provider
     * @return array{teamId: int, form: array<string, mixed>}
     */
    private function createSourceProps(Request $request, string $provider): array
    {
        $forms = app(SourceController::class)->createForms($request);

        return ['teamId' => $forms['teamId'], 'form' => $forms[$provider]];
    }
}
