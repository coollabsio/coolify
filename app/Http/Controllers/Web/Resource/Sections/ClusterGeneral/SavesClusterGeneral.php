<?php

namespace App\Http\Controllers\Web\Resource\Sections\ClusterGeneral;

use App\Http\Controllers\Web\Resource\ConfigurationResource;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\NodeWorkload;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * The endpoints of Sections\{ClusterGeneralSection,ClusterDatabaseGeneralSection}.
 */
trait SavesClusterGeneral
{
    use ToastsHandledErrors;

    /**
     * Authorizes `update` on the workload of the route and runs the save. It answers a success toast and the saved values
     * of the form, a 422 with the errors by form field, or an error toast.
     *
     * @param  callable(NodeWorkload): string  $save  Answers the text of the success toast.
     * @param  (callable(NodeWorkload): array<string, mixed>)|null  $values  The saved values of the form.
     */
    private function saveWorkload(Request $request, callable $save, ?callable $values = null): JsonResponse
    {
        /** @var NodeWorkload $workload */
        $workload = ConfigurationResource::fromRequest($request)->resource;
        $this->authorize('update', $workload);
        try {
            $message = $save($workload);
        } catch (ValidationException|AuthorizationException|HttpExceptionInterface $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            return SectionResponse::error($this->handledErrorMessage($exception));
        }

        return SectionResponse::toasts([['success', 'Success', $message]], [
            'saved' => true,
            'values' => $values === null ? null : $values($workload->refresh()),
        ]);
    }

    /**
     * Texts of the JSON body as the user typed them: TrimStrings and ConvertEmptyStringsToNull change $request->input(), but
     * skip Livewire requests. A missing text is empty.
     *
     * @param  list<string>  $fields
     * @return array<string, string>
     */
    private function texts(Request $request, array $fields): array
    {
        $body = json_decode($request->getContent(), true);
        $values = [];
        foreach ($fields as $field) {
            $value = is_array($body) ? ($body[$field] ?? '') : '';
            if (! is_string($value)) {
                throw ValidationException::withMessages([$field => 'This field must be a text.']);
            }
            $values[$field] = $value;
        }

        return $values;
    }
}
