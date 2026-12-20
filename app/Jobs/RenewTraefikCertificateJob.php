<?php

namespace App\Jobs;

use App\Actions\Proxy\GetTraefikCertificates;
use App\Actions\Proxy\SaveTraefikAcmeFile;
use App\Models\Server;
use App\Services\TraefikAcmeService;
use DateTimeInterface;
use Illuminate\Bus\Queueable;
use Illuminate\Contracts\Queue\ShouldBeEncrypted;
use Illuminate\Contracts\Queue\ShouldQueue;
use Illuminate\Foundation\Bus\Dispatchable;
use Illuminate\Queue\InteractsWithQueue;
use Illuminate\Queue\Middleware\WithoutOverlapping;
use Illuminate\Queue\SerializesModels;
use Illuminate\Support\Sleep;

class RenewTraefikCertificateJob implements ShouldBeEncrypted, ShouldQueue
{
    use Dispatchable, InteractsWithQueue, Queueable, SerializesModels;

    public $timeout = 600;

    public $maxExceptions = 1;

    public function __construct(public Server $server, public string $certificateId) {}

    public function middleware(): array
    {
        return [(new WithoutOverlapping('renew-traefik-certificate-'.$this->server->uuid))->expireAfter($this->timeout + 60)->releaseAfter(30)];
    }

    public function retryUntil(): DateTimeInterface
    {
        return now()->addHour();
    }

    public function handle(GetTraefikCertificates $getCertificates, TraefikAcmeService $acme): void
    {
        $original = (string) $getCertificates->contents($this->server);
        $old = collect($acme->certificates($original))->firstWhere('id', $this->certificateId);
        if ($old === null) {
            return;
        }

        SaveTraefikAcmeFile::run($this->server, $acme->deleteCertificates($original, [$this->certificateId]));
        $renewed = false;
        try {
            RestartProxyJob::dispatchSync($this->server);
            for ($attempt = 0; $attempt < 60 && ! $renewed; $attempt++) {
                Sleep::for(5)->seconds();
                $current = $getCertificates->contents($this->server);
                $renewed = $current !== null && collect($acme->certificates($current))
                    ->contains(fn (array $new) => $new['main_domain'] === $old['main_domain'] && $new['id'] !== $old['id']);
            }
        } finally {
            if (! $renewed) {
                $current = $getCertificates->contents($this->server);
                SaveTraefikAcmeFile::run($this->server, $current === null ? $original : $acme->restoreCertificates($current, $original, [$this->certificateId]));
                RestartProxyJob::dispatchSync($this->server);
            }
        }
    }
}
