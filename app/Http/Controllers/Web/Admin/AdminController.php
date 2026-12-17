<?php

namespace App\Http\Controllers\Web\Admin;

use App\Actions\Admin\ImpersonateUser;
use App\Actions\Admin\StopImpersonation;
use App\Http\Controllers\Controller;
use App\Models\Team;
use App\Models\User;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Support\Facades\Auth;
use Inertia\Inertia;
use Inertia\Response;

/**
 * The Svelte (Inertia) version of the instance admin page (Livewire\Admin\Index). Like the Livewire page, it exists
 * only on Coolify Cloud and in development, and only the root user (id 0) opens it, also while it impersonates
 * another user (session impersonator_id 0). Only the root user itself switches into another user.
 */
class AdminController extends Controller
{
    public function index(Request $request): Response
    {
        $this->authorizeAdminAccess();

        return Inertia::render('Admin/Index', [
            'title' => 'Admin | Coolify',
            'currentUser' => ['name' => $request->user()->name, 'email' => $request->user()->email],
            'activeSubscribers' => Team::whereRelation('subscription', 'stripe_invoice_paid', true)->count(),
            'inactiveSubscribers' => Team::whereRelation('subscription', 'stripe_invoice_paid', false)->count(),
            'impersonating' => (bool) session('impersonating'),
        ]);
    }

    /** Search of the user lookup (submitSearch()). */
    public function search(Request $request): JsonResponse
    {
        $this->authorizeAdminAccess();
        $search = $request->input('search');
        $search = is_string($search) ? $search : '';
        if ($search === '') {
            return response()->json(['users' => []]);
        }

        $users = User::where(function ($query) use ($search) {
            $query->where('name', 'like', "%{$search}%")
                ->orWhere('email', 'like', "%{$search}%");
        })->get();

        return response()->json(['users' => $users->map(fn (User $user): array => [
            'id' => $user->id,
            'name' => $user->name,
            'email' => $user->email,
            'hasActiveSubscription' => $user->teams()->whereRelation('subscription', 'stripe_invoice_paid', true)->exists(),
        ])->values()->all()]);
    }

    /** Switch user (switchUser()): the dashboard of the user, as a full page load. */
    public function switchUser(Request $request): JsonResponse
    {
        $this->authorizeAdminAccess();
        if (Auth::id() !== 0) {
            abort(403);
        }
        $request->validate(['userId' => ['required', 'integer']]);
        ImpersonateUser::run($request->integer('userId'));

        return response()->json(['redirect' => route('dashboard', absolute: false)]);
    }

    /** Return to root user (back()). */
    public function back(): JsonResponse
    {
        $this->authorizeAdminAccess();
        if (StopImpersonation::run()) {
            return response()->json(['redirect' => route('admin.index', absolute: false)]);
        }

        return response()->json([]);
    }

    /** Like the mount() of Livewire\Admin\Index: only on Coolify Cloud and in development, only for the root user. */
    private function authorizeAdminAccess(): void
    {
        if (! isCloud() && ! isDev()) {
            abort(403);
        }
        if (! Auth::check() || (Auth::id() !== 0 && session('impersonator_id') !== 0)) {
            abort(403);
        }
    }
}
