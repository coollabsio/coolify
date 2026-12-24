<?php

namespace App\Http\Controllers\Web\Cluster;

use App\Http\Controllers\Controller;
use App\Http\Controllers\Web\Cluster\NodePages\NodePage;
use App\Support\NodeLayout;
use Illuminate\Http\RedirectResponse;
use Illuminate\Http\Request;
use Illuminate\Routing\Route;
use Illuminate\Support\Facades\File;
use Inertia\Inertia;
use Inertia\Response;
use ReflectionClass;

/**
 * The Svelte (Inertia) version of the pages of a cluster server. Every GET route of `cluster-server/{node_uuid}` points
 * here. The class of the page is in NodePages/; NodePage documents how to add one.
 */
class NodePageController extends Controller
{
    use FindsClusterRecords;

    /** @var array<string, class-string<NodePage>>|null */
    private static ?array $pages = null;

    public function show(Request $request, string $node_uuid): Response|RedirectResponse
    {
        $pageClass = self::pages()[$request->route()->getName()] ?? null;
        if ($pageClass === null) {
            return redirect()->to($request->fullUrlWithQuery(['ui' => 'livewire']));
        }

        $node = $this->findNode($request, $node_uuid);
        $page = app($pageClass);

        return Inertia::render($pageClass::component(), [
            'title' => $page->title($node),
            ...NodeLayout::props($node, $request->user()),
            ...$page->props($node, $request),
        ]);
    }

    /** UiStack::svelteUris(): only the routes with a page class open as Svelte pages; links to the others load in full. */
    public static function hasSvelteVersion(Route $route): bool
    {
        return isset(self::pages()[$route->getName()]);
    }

    /** Registers the action routes of every page. routes/web.php calls it in the `cluster-server/{node_uuid}` group. */
    public static function routes(): void
    {
        foreach (self::pages() as $pageClass) {
            $pageClass::routes();
        }
    }

    /** @return array<string, class-string<NodePage>> By route name. */
    private static function pages(): array
    {
        if (self::$pages === null) {
            self::$pages = [];
            foreach (File::files(__DIR__.'/NodePages') as $file) {
                $class = __NAMESPACE__.'\\NodePages\\'.$file->getBasename('.php');
                if (is_subclass_of($class, NodePage::class) && ! (new ReflectionClass($class))->isAbstract()) {
                    self::$pages[$class::routeName()] = $class;
                }
            }
        }

        return self::$pages;
    }
}
