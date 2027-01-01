<?php

namespace App\Actions\Node;

use App\Models\NodeCluster;
use App\Models\Team;
use App\Models\User;
use App\Rules\PrivateIpv4Cidr;
use DomainException;
use Illuminate\Support\Facades\Cache;
use Illuminate\Support\Facades\DB;
use Illuminate\Validation\Rule;
use InvalidArgumentException;
use Lorisleiva\Actions\Concerns\AsAction;

class CreateNodeCluster
{
    use AsAction;

    /**
     * The validation rules of the "New cluster" form (Livewire\NodeCluster\Index and Web\ServerController).
     *
     * @return array<string, array<int, mixed>>
     */
    public static function rules(Team $team): array
    {
        return [
            'name' => ['required', 'string', 'max:255', Rule::unique('node_clusters')->where('team_id', $team->id)],
            'description' => ['nullable', 'string', 'max:1000'],
            'cidr' => ['nullable', 'string', 'max:64', new PrivateIpv4Cidr],
        ];
    }

    public function handle(Team $team, User $creator, string $name, ?string $description = null, ?string $cidr = null): NodeCluster
    {
        return Cache::lock('node-cluster:cidr-allocation', 10)->block(5, function () use ($team, $creator, $name, $description, $cidr): NodeCluster {
            return DB::transaction(function () use ($team, $creator, $name, $description, $cidr): NodeCluster {
                $cidr ??= $this->nextCidr($team);
                try {
                    $cidr = PrivateIpv4Cidr::range($cidr)['canonical'];
                } catch (InvalidArgumentException $exception) {
                    throw new DomainException($exception->getMessage(), previous: $exception);
                }
                // Each cluster is its own WireGuard mesh and a Node joins one cluster, so only clusters of the same team must not overlap.
                if (NodeCluster::query()->where('team_id', $team->id)->lockForUpdate()->get(['cidr'])->contains(fn (NodeCluster $cluster): bool => PrivateIpv4Cidr::overlaps($cluster->cidr, $cidr))) {
                    throw new DomainException('The cluster CIDR overlaps another cluster network of this team.');
                }
                $hostAddress = PrivateIpv4Cidr::firstContainedAddress($cidr, [PrivateIpv4Cidr::coolifyHostAddress()]);
                if ($hostAddress !== null) {
                    throw new DomainException("The cluster CIDR contains the Coolify server address {$hostAddress}. Choose a range that does not include it.");
                }

                return NodeCluster::query()->create(['team_id' => $team->id, 'created_by_user_id' => $creator->id, 'name' => $name, 'description' => $description, 'cidr' => $cidr]);
            });
        });
    }

    private function nextCidr(Team $team): string
    {
        $used = NodeCluster::query()->where('team_id', $team->id)->pluck('cidr')->all();
        $hostAddress = PrivateIpv4Cidr::coolifyHostAddress();
        for ($i = 0; $i < 4096; $i++) {
            $cidr = '10.'.(240 + intdiv($i, 256)).'.'.($i % 256).'.0/24';
            if (PrivateIpv4Cidr::firstContainedAddress($cidr, [$hostAddress]) === null
                && ! collect($used)->contains(fn (string $existing): bool => PrivateIpv4Cidr::overlaps($existing, $cidr))) {
                return $cidr;
            }
        }
        throw new DomainException('No automatic cluster CIDR is available.');
    }
}
