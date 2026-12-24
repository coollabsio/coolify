<?php

namespace App\Http\Controllers;

use App\Actions\Node\StageNodeDatabaseUpload;
use App\Models\NodeWorkload;
use Illuminate\Foundation\Auth\Access\AuthorizesRequests;
use Illuminate\Http\JsonResponse;
use Illuminate\Http\Request;
use Illuminate\Routing\Controller as BaseController;
use RuntimeException;

/** The browser upload of an import into a cluster database (decision 0034), with the v4 chunk upload. */
class NodeDatabaseUploadController extends BaseController
{
    use AuthorizesRequests;

    public function upload(Request $request, string $workloadUuid): JsonResponse
    {
        $workload = NodeWorkload::query()
            ->where('uuid', $workloadUuid)
            ->whereNotNull('database_type')
            ->whereIn('team_id', $request->user()->teams()->pluck('teams.id'))
            ->first();
        if ($workload === null) {
            return response()->json(['error' => 'Database not found.'], 404);
        }
        $this->authorize('update', $workload);

        try {
            $result = StageNodeDatabaseUpload::receive($request, $workload, (string) $request->input('dzuuid', ''), $request->user());
        } catch (RuntimeException $exception) {
            $status = $exception->getCode();

            return response()->json(['error' => $exception->getMessage()], $status >= 400 && $status < 600 ? $status : 422);
        }
        if (! $result['done']) {
            return response()->json(['done' => $result['percentage'], 'status' => true]);
        }

        return response()->json(['upload_id' => $result['upload']['upload_id'] ?? null, 'filename' => $result['upload']['filename'] ?? null, 'size' => $result['upload']['size'] ?? null]);
    }
}
