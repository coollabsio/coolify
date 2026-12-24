<?php

namespace App\Http\Controllers\Web\Cluster\NodePages;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Cluster\FindsClusterRecords;
use App\Http\Controllers\Web\Resource\SectionResponse;
use App\Http\Controllers\Web\Server\Concerns\ToastsHandledErrors;
use App\Models\Node;
use App\Support\NodePageActions;
use Illuminate\Auth\Access\AuthorizationException;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Str;
use Illuminate\Validation\ValidationException;
use Symfony\Component\HttpKernel\Exception\HttpExceptionInterface;
use Throwable;

/**
 * One Svelte page of a cluster server (`cluster-server/{node_uuid}/*`). NodeDangerPage is the reference.
 *
 * To add a page:
 * 1. Put a class that extends this one in this directory. NodePageController finds it (no registration), and the
 *    route of routeName() then opens in Svelte. A route without a class here keeps its Livewire page.
 * 2. Add the page component: component() 'Node/Danger' is resources/js/inertia/pages/Node/Danger.svelte. It wraps its
 *    body in `<NodeLayout {nodeLayout} activeMenu="danger">` (components/cluster/NodeLayout.svelte: top bar, heading,
 *    and menu). activeMenu is the `key` of an item in App\Support\NodeLayout.
 *
 * NodePageController finds the Node like the Livewire mount() (current team, `view`, 404 when Nodes are not in use),
 * and passes `title`, `nodeLayout`, and props(). The checks that only this page has (nodesEnabled(), another ability)
 * belong at the start of props(): abort_unless() or $this->authorize().
 *
 * Actions and data that the page loads later: register them in routes(). It runs inside the `cluster-server/{node_uuid}`
 * group, so a URI is relative to the server. Name them `node.<page>.<action>`. A polled GET can live there, because
 * SwitchToResourceTeam does not switch the team for a node_uuid. In the endpoint:
 * - Find the Node with $this->findNode($request, $node_uuid) (all teams of the user, `view`), then authorize the
 *   ability of the Livewire method.
 * - Answer with answer() for components/node/action.ts, or SectionResponse::toasts() for components/resource/section.ts sectionRequest(url, data, {reload: ['prop']}).
 * - Wrap props that a poll or an action reloads in a closure, and keep the values of a form in a prop of its own.
 */
abstract class NodePage extends Controller
{
    use FindsClusterRecords;
    use ToastsHandledErrors;

    /** The name of the GET route in routes/web.php, for example `node.danger`. */
    abstract public static function routeName(): string;

    /** The Inertia page component, for example `Node/Danger`. */
    abstract public static function component(): string;

    /**
     * The props of the page component. Do not send a value that the Livewire page hides from this user.
     *
     * @return array<string, mixed>
     */
    abstract public function props(Node $node, Request $request): array;

    /** The <x-slot:title> of the Livewire page. */
    public function title(Node $node): string
    {
        return Str::limit($node->name, 24).' | Server | Coolify';
    }

    /** Registers the action routes of the page. */
    public static function routes(): void {}

    /** The actions that the page shares with the Livewire component. */
    protected function actions(Request $request, Node $node): NodePageActions
    {
        return new NodePageActions($node, $request->user());
    }

    /**
     * Runs an action and answers its toasts, with `succeeded` for the client. Like handleError() in Livewire, an error
     * shows as a toast; a refused authorization and a missing record keep their status code. With `$fieldErrors`, a
     * ValidationException answers 422, and the form shows the messages under its fields.
     *
     * @param  callable(): (array{0: string, 1: string}|list<array{0: string, 1: string}>)  $action
     */
    protected function answer(callable $action, bool $fieldErrors = false): JsonResponse
    {
        try {
            $toasts = $action();
        } catch (AuthorizationException|HttpExceptionInterface $exception) {
            throw $exception;
        } catch (Throwable $exception) {
            if ($fieldErrors && $exception instanceof ValidationException) {
                throw $exception;
            }

            return SectionResponse::toasts([['error', 'Error', $this->handledErrorMessage($exception)]], ['succeeded' => false]);
        }

        return SectionResponse::toasts(array_map(
            fn (array $toast): array => [$toast[0], ucfirst($toast[0]), $toast[1]],
            is_array($toasts[0]) ? $toasts : [$toasts],
        ), ['succeeded' => true]);
    }
}
