<?php

namespace App\Actions\Sentinel;

use App\Models\Node;
use Carbon\CarbonImmutable;
use Firebase\JWT\JWT;
use Illuminate\Support\Str;
use RuntimeException;

class IssueFluxCredential
{
    /**
     * @param  list<string>  $capabilities
     * @return array{credential: string, expires_at: CarbonImmutable, capabilities: list<string>}
     */
    public function issue(Node $node, array $capabilities, int $protocolMin, int $protocolMax): array
    {
        $privateKey = config('constants.flux.signing_private_key');
        $keyId = config('constants.flux.signing_key_id');
        $issuer = config('constants.flux.issuer');
        if (! is_string($privateKey) || $privateKey === '' || ! is_string($keyId) || $keyId === '' || ! is_string($issuer) || $issuer === '') {
            throw new RuntimeException('Flux signing configuration is incomplete.');
        }

        $now = CarbonImmutable::now();
        $expiresAt = $now->addMinutes(15);
        $grantedCapabilities = array_values(array_intersect([
            'system.ping.v1',
            'system.info.v1',
            'container.list.v1',
            'workload.deploy.v1',
            'workload.resources.v1',
            'workload.lifecycle.v1',
            'network.cluster.leave.v1',
            'network.wireguard.key.ensure.v1',
            'network.wireguard.inspect.v1',
            'network.wireguard.reconcile.v1',
            'network.firewall.inspect.v1',
            'network.firewall.reconcile.v1',
            'discovery.corrosion.inspect.v1',
            'discovery.corrosion.reconcile.v1',
            'ingress.reconcile.v1',
            'ingress.tls.v1',
            'ingress.tls_rotation.v1',
            'ingress.routes.v2',
            'ingress.route_options.v1',
            'ingress.sticky_sessions.v1',
            'ingress.maintenance.v1',
            'ingress.certificate.import.v1',
            'ingress.trusted_forwards.v1',
            'logs.read.v1',
            'container.logs.v1',
            'trust.bundle.update.v1',
            'volume.mounts.v1',
            'volume.delete.v1',
            'volume.serve.v1',
            'volume.receive.v1',
            'volume.transfer.v1',
            'volume.verify.v1',
            'volume.backup.v1',
            'database.dump.v1',
            'database.restore.v1',
            'database.import.v1',
            'database.import.host_file.v1',
            'volume.import.v1',
            'workload.stop_timeout.v1',
            'workload.healthcheck.v1',
            'workload.healthcheck.exec.v1',
            'workload.secrets.v1',
            'workload.secrets.owner.v1',
            'workload.rolling_deploy.v1',
            'workload.instances.v1',
            'workload.dns_search.v1',
            'workload.files.v1',
            'workload.container_socket.v1',
            'workload.user.v1',
            'workload.runtime_options.v1',
            'workload.runtime_options.v2',
            'workload.gpu.v1',
            'workload.reconcile.v1',
            'network.firewall.stack_rules.v1',
            'network.firewall.published_ports.v1',
            'network.firewall.ingress_process.v1',
            'network.firewall.outbound.v1',
            'network.published_ports.local.v1',
            'discovery.names.underscore.v1',
            'image.build.v1',
            'image.build.private_git.v1',
            'image.load.v1',
            'image.serve.v1',
            'image.fetch.v1',
            'image.prune.v1',
            'image.build.external_push.v1',
            'image.build.external_image.v1',
            'image.build.variables.v1',
            'image.build.inline_dockerfile.v1',
            'image.build.target.v1',
            'image.build.static.v1',
            'image.build.untrusted_source.v1',
            'image.build.concurrent.v1',
            'image.build.git_options.v1',
            'image.build.git_https_username.v1',
            'workload.registry_auth.v1',
            'builder.reconcile.v1',
            'workload.exec.v1',
            'workload.terminal.v1',
        ], $capabilities));

        $credential = JWT::encode([
            'iss' => $issuer,
            'aud' => 'flux',
            'purpose' => 'node-control-channel',
            'sub' => $node->uuid,
            'jti' => (string) Str::uuid(),
            'iat' => $now->timestamp,
            'nbf' => $now->subSeconds(5)->timestamp,
            'exp' => $expiresAt->timestamp,
            'caps' => $grantedCapabilities,
            'pmin' => max(1, $protocolMin),
            'pmax' => min(1, $protocolMax),
        ], $privateKey, 'EdDSA', $keyId);

        return [
            'credential' => $credential,
            'expires_at' => $expiresAt,
            'capabilities' => $grantedCapabilities,
        ];
    }
}
