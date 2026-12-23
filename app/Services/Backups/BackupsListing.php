<?php

namespace App\Services\Backups;

use App\Enums\BackupCoverageStatus;
use Illuminate\Support\Collection;

/**
 * The team Backups page for one list state: the rows of TeamBackups with the search and the status, server, and
 * project filters. The logic of Livewire\Fleet\Backups and of its Svelte version (Web\Fleet\BackupsController).
 */
final class BackupsListing
{
    public readonly string $search;

    /** @var list<string> Server UUIDs that match an option. */
    public readonly array $servers;

    /** @var list<string> Project UUIDs that match an option. */
    public readonly array $projects;

    /** @var list<string> BackupCoverageStatus values. */
    public readonly array $statuses;

    /** @var array<string, string> Server names by UUID, sorted by name. */
    public readonly array $serverOptions;

    /** @var array<string, string> Project names by UUID, sorted by name. */
    public readonly array $projectOptions;

    /** @var Collection<int, array<string, mixed>> The rows of the server, project, and search filters. */
    public readonly Collection $inScope;

    /** @var Collection<int, array<string, mixed>> The rows that the table shows, on all its pages. */
    public readonly Collection $shown;

    /**
     * @param  mixed  $servers  Server UUIDs; malformed values (a string, nested arrays) are dropped.
     * @param  mixed  $projects  Project UUIDs.
     * @param  mixed  $statuses  BackupCoverageStatus values.
     */
    public function __construct(public readonly TeamBackups $backups, mixed $search, mixed $servers, mixed $projects, mixed $statuses)
    {
        $this->search = is_string($search) ? $search : '';
        $filters = self::normalize($servers, $projects, $statuses);
        $this->statuses = $filters['statuses'];
        $rows = $backups->rows;

        $this->serverOptions = $rows->pluck('server')->filter()->unique('id')
            ->mapWithKeys(fn ($server) => [$server->uuid => $server->name])->sort(SORT_NATURAL | SORT_FLAG_CASE)->all();
        $this->projectOptions = $rows->pluck('project')->filter()->unique('id')
            ->mapWithKeys(fn ($project) => [$project->uuid => $project->name])->sort(SORT_NATURAL | SORT_FLAG_CASE)->all();
        $this->servers = array_values(array_intersect($filters['servers'], array_keys($this->serverOptions)));
        $this->projects = array_values(array_intersect($filters['projects'], array_keys($this->projectOptions)));

        // The chips count the rows of the server, project, and search filters, so they say what a click shows.
        $needle = mb_strtolower(trim($this->search));
        $this->inScope = $rows->filter(fn (array $row): bool => ($this->servers === [] || in_array($row['server']?->uuid, $this->servers, true))
            && ($this->projects === [] || in_array($row['project']?->uuid, $this->projects, true))
            && ($needle === '' || str_contains(mb_strtolower($row['name'].' '.$row['typeLabel'].' '.$row['project']?->name.' '.$row['server']?->name), $needle)))
            ->values();
        $this->shown = $this->statuses === []
            ? $this->inScope
            : $this->inScope->filter(fn (array $row): bool => in_array($row['status']->value, $this->statuses, true))->values();
    }

    /**
     * Keeps only string values, and only known statuses. Servers and projects are checked against the options.
     *
     * @return array{servers: list<string>, projects: list<string>, statuses: list<string>}
     */
    public static function normalize(mixed $servers, mixed $projects, mixed $statuses): array
    {
        $strings = fn (mixed $values): array => array_values(array_unique(array_filter(is_array($values) ? $values : [], 'is_string')));

        return [
            'servers' => $strings($servers),
            'projects' => $strings($projects),
            'statuses' => array_values(array_intersect($strings($statuses), array_column(BackupCoverageStatus::cases(), 'value'))),
        ];
    }

    /**
     * @return Collection<string, int> Keyed by BackupCoverageStatus value.
     */
    public function statusCounts(): Collection
    {
        return $this->inScope->countBy(fn (array $row): string => $row['status']->value);
    }

    public function hasFilters(): bool
    {
        return $this->servers !== [] || $this->projects !== [] || $this->statuses !== [] || trim($this->search) !== '';
    }

    public function hasResources(): bool
    {
        return $this->backups->rows->isNotEmpty();
    }
}
